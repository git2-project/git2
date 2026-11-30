package authsvc

import (
	"context"
	"errors"
	"strings"
)

// ErrBadCredentials means the secret is not a usable personal access token
// of that username: unknown, revoked or expired, another user's, the account
// is disabled, or it is a password. Callers answer all of them the same way,
// so a caller cannot tell which accounts exist.
var ErrBadCredentials = errors.New("invalid credentials")

// Credentials checks a username and personal access token, for clients that
// sign in on every request instead of holding a session: Git over HTTPS
// through the gateway (FR-27). The account password is not accepted
// (docs/design/pat-v0.md, "Where a token works").
type Credentials struct {
	pats PATVerifier
}

func NewCredentials(pats PATVerifier) *Credentials {
	return &Credentials{pats: pats}
}

// Check returns the token owner and the token's scopes, ErrBadCredentials,
// or another error when the store cannot answer. That error must not read
// as a refusal: callers answer it with 503, never 401 (NFR-22).
//
// The username must be the token owner's, ignoring case, so a Git client
// keeps one credential per account. A password is refused without a lookup;
// the time that takes says nothing about which accounts exist, since no
// account is looked up by name.
func (c *Credentials) Check(ctx context.Context, username, secret string) (User, []Scope, error) {
	if !IsPAT(secret) {
		return User{}, nil, ErrBadCredentials
	}
	pat, u, err := c.pats.FindUsablePAT(ctx, HashPAT(secret))
	if errors.Is(err, ErrPATNotFound) {
		return User{}, nil, ErrBadCredentials
	}
	if err != nil {
		return User{}, nil, err
	}
	if !strings.EqualFold(username, u.Username) {
		return User{}, nil, ErrBadCredentials
	}
	touchPAT(ctx, c.pats, pat.ID)
	return u, pat.Scopes, nil
}
