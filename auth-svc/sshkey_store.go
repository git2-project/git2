package authsvc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SSH keys live in auth_svc.ssh_keys (010_auth_ssh_keys.sql).

const sshKeyColumns = `id, user_id, title, key_type, public_key, fingerprint, created_at, last_used_at`

func scanSSHKey(row pgx.Row) (SSHKey, error) {
	var k SSHKey
	err := row.Scan(&k.ID, &k.UserID, &k.Title, &k.KeyType, &k.PublicKey, &k.Fingerprint, &k.CreatedAt, &k.LastUsedAt)
	return k, err
}

func (s *PostgresStore) CreateSSHKey(ctx context.Context, k SSHKey) (SSHKey, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return SSHKey{}, fmt.Errorf("generate key id: %w", err)
	}
	created, err := scanSSHKey(s.db.QueryRow(ctx, `
		INSERT INTO auth_svc.ssh_keys (id, user_id, title, key_type, public_key, fingerprint)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+sshKeyColumns,
		id, k.UserID, k.Title, k.KeyType, k.PublicKey, k.Fingerprint))
	if isUniqueViolation(err, "ssh_keys_fingerprint_key") {
		return SSHKey{}, ErrSSHKeyTaken
	}
	if err != nil {
		return SSHKey{}, fmt.Errorf("create SSH key: %w", err)
	}
	return created, nil
}

func (s *PostgresStore) ListSSHKeys(ctx context.Context, userID uuid.UUID) ([]SSHKey, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+sshKeyColumns+` FROM auth_svc.ssh_keys
		WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list SSH keys: %w", err)
	}
	defer rows.Close()
	out := []SSHKey{}
	for rows.Next() {
		k, err := scanSSHKey(rows)
		if err != nil {
			return nil, fmt.Errorf("list SSH keys: %w", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list SSH keys: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) DeleteSSHKey(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM auth_svc.ssh_keys WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete SSH key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSSHKeyNotFound
	}
	return nil
}
