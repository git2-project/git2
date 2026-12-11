package authsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// An identity is a provider's subject (the "sub" claim) linked to one git2
// user, in auth_svc.user_identities (008_auth_oidc.sql).

var (
	// ErrIdentityTaken means the user already has another identity at this
	// provider, or the subject is already linked (a concurrent first
	// sign-in).
	ErrIdentityTaken = errors.New("identity already linked")
	// ErrProviderChanged means the provider's issuer or client ID changed,
	// or it was disabled or deleted, while the sign-in was running. The
	// identity is not linked: its sub was issued by the old settings.
	ErrProviderChanged = errors.New("oidc provider changed during sign-in")
)

// FindUserByIdentity returns the user linked to the provider's subject.
// ErrNotFound when there is none.
func (s *PostgresStore) FindUserByIdentity(ctx context.Context, providerID uuid.UUID, subject string) (User, error) {
	return s.findOne(ctx, `
		SELECT `+prefixed("u.", userColumns)+`
		FROM auth_svc.user_identities i JOIN auth_svc.users u ON u.id = i.user_id
		WHERE i.provider_id = $1 AND i.subject = $2`, providerID, subject)
}

// LinkIdentity links the provider's subject to an existing user.
// ErrIdentityTaken, ErrProviderChanged.
func (s *PostgresStore) LinkIdentity(ctx context.Context, p OIDCProvider, subject string, userID uuid.UUID, email string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := providerUnchanged(ctx, tx, p); err != nil {
			return err
		}
		return insertIdentity(ctx, tx, p.ID, subject, userID, email)
	})
}

// CreateUserWithIdentity creates the user and links the identity to it in
// one transaction, so a first sign-in never leaves an account without its
// identity. ErrEmailExists, ErrUsernameExists, ErrIdentityTaken,
// ErrProviderChanged.
func (s *PostgresStore) CreateUserWithIdentity(ctx context.Context, u User, p OIDCProvider, subject, email string) (User, error) {
	var created User
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := providerUnchanged(ctx, tx, p); err != nil {
			return err
		}
		var err error
		if created, err = insertUser(ctx, tx, u); err != nil {
			return err
		}
		return insertIdentity(ctx, tx, p.ID, subject, created.ID, email)
	})
	if err != nil {
		return User{}, err
	}
	return created, nil
}

// providerUnchanged holds a share lock on the provider row until the
// transaction ends, if it still has the issuer and client ID the sign-in
// used and is enabled. admin-api changes the issuer or client ID under FOR
// UPDATE and only while no identity is linked (UpdateOIDCProvider), so no
// link made under the old settings can slip in after such a change.
func providerUnchanged(ctx context.Context, tx pgx.Tx, p OIDCProvider) error {
	var one int
	err := tx.QueryRow(ctx, `
		SELECT 1 FROM auth_svc.oidc_providers
		WHERE id = $1 AND issuer = $2 AND client_id = $3 AND enabled
		FOR SHARE`, p.ID, p.Issuer, p.ClientID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProviderChanged
	}
	if err != nil {
		return fmt.Errorf("check oidc provider: %w", err)
	}
	return nil
}

func insertIdentity(ctx context.Context, tx pgx.Tx, providerID uuid.UUID, subject string, userID uuid.UUID, email string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO auth_svc.user_identities (provider_id, subject, user_id, email) VALUES ($1, $2, $3, $4)`,
		providerID, subject, userID, email)
	if isUniqueViolation(err, "user_identities_pkey") || isUniqueViolation(err, "user_identities_provider_user_key") {
		return ErrIdentityTaken
	}
	if err != nil {
		return fmt.Errorf("link identity: %w", err)
	}
	return nil
}

// TouchIdentity records a sign-in through the identity and the email the
// provider gave this time.
func (s *PostgresStore) TouchIdentity(ctx context.Context, providerID uuid.UUID, subject, email string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE auth_svc.user_identities SET email = $3, last_sign_in_at = now()
		WHERE provider_id = $1 AND subject = $2`, providerID, subject, email)
	if err != nil {
		return fmt.Errorf("touch identity: %w", err)
	}
	return nil
}

// prefixed qualifies every column of a comma-separated list with prefix.
func prefixed(prefix, columns string) string {
	cols := strings.Split(columns, ",")
	for i, c := range cols {
		cols[i] = prefix + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}
