package authsvc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PATs live in auth_svc.personal_access_tokens (009_auth_personal_access_tokens.sql).

const patColumns = `id, user_id, name, token_prefix, scopes, expires_at, created_at, last_used_at`

func scanPAT(row pgx.Row, extra ...any) (PAT, error) {
	var p PAT
	var scopes []string
	dest := append([]any{&p.ID, &p.UserID, &p.Name, &p.Prefix, &scopes, &p.ExpiresAt, &p.CreatedAt, &p.LastUsedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return PAT{}, err
	}
	p.Scopes = make([]Scope, len(scopes))
	for i, s := range scopes {
		p.Scopes[i] = Scope(s)
	}
	return p, nil
}

func scopeStrings(in []Scope) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = string(s)
	}
	return out
}

func (s *PostgresStore) CreatePAT(ctx context.Context, p NewPAT) (PAT, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return PAT{}, fmt.Errorf("generate token id: %w", err)
	}
	var created PAT
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The user row lock makes the count and the insert one step, so two
		// creates at once cannot both pass the cap.
		var n int
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM auth_svc.personal_access_tokens WHERE user_id = u.id)
			FROM auth_svc.users u WHERE u.id = $1 FOR UPDATE`, p.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPATsPerUser {
			return ErrPATLimit
		}
		var err error
		created, err = scanPAT(tx.QueryRow(ctx, `
			INSERT INTO auth_svc.personal_access_tokens (id, user_id, name, token_hash, token_prefix, scopes, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING `+patColumns,
			id, p.UserID, p.Name, p.Hash, p.Prefix, scopeStrings(p.Scopes), p.ExpiresAt))
		return err
	})
	switch {
	case errors.Is(err, ErrPATLimit):
		return PAT{}, err
	case isUniqueViolation(err, "personal_access_tokens_user_name_key"):
		return PAT{}, ErrPATNameTaken
	case err != nil:
		return PAT{}, fmt.Errorf("create token: %w", err)
	}
	return created, nil
}

func (s *PostgresStore) ListPATs(ctx context.Context, userID uuid.UUID) ([]PAT, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+patColumns+` FROM auth_svc.personal_access_tokens
		WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	defer rows.Close()
	out := []PAT{}
	for rows.Next() {
		p, err := scanPAT(rows)
		if err != nil {
			return nil, fmt.Errorf("list tokens: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) DeletePAT(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM auth_svc.personal_access_tokens WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete token: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPATNotFound
	}
	return nil
}

// FindUsablePAT checks expiry, the account and tokens_valid_after with the
// database clock, the clock DisableUser writes with.
func (s *PostgresStore) FindUsablePAT(ctx context.Context, hash []byte) (PAT, User, error) {
	var u User
	p, err := scanPAT(s.db.QueryRow(ctx, `
		SELECT `+prefixed("t.", patColumns)+`, `+prefixed("u.", userColumns)+`
		FROM auth_svc.personal_access_tokens t JOIN auth_svc.users u ON u.id = t.user_id
		WHERE t.token_hash = $1
		  AND (t.expires_at IS NULL OR t.expires_at > now())
		  AND u.is_active
		  AND (u.tokens_valid_after IS NULL OR t.created_at > u.tokens_valid_after)`, hash),
		&u.ID, &u.Email, &u.Username, &u.PasswordHash, &u.IsActive, &u.Role, &u.TokensValidAfter, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PAT{}, User{}, ErrPATNotFound
	}
	if err != nil {
		return PAT{}, User{}, fmt.Errorf("find token: %w", err)
	}
	return p, u, nil
}

func (s *PostgresStore) TouchPAT(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.Exec(ctx, `
		UPDATE auth_svc.personal_access_tokens SET last_used_at = now()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, id)
	if err != nil {
		return fmt.Errorf("touch token: %w", err)
	}
	return nil
}
