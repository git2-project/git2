package authsvc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Personal access tokens (PATs): docs/design/pat-v0.md (WBS-3.2).

// Scope limits what a PAT may do. Write includes read.
type Scope string

const (
	ScopeRead  Scope = "read"
	ScopeWrite Scope = "write"
)

const (
	// patPrefix starts every PAT, so secret scanners find leaked ones and a
	// PAT is told from a JWT without a lookup.
	patPrefix = "git2_pat_"
	// patSecretLen base62 characters carry about 238 bits.
	patSecretLen = 40
	// patShownLen is how much of a token the list shows: the prefix and four
	// characters of the secret.
	patShownLen = len(patPrefix) + 4

	maxPATNameLen = 100
	// MaxPATsPerUser caps how many tokens one user may hold, so a script
	// that creates tokens in a loop cannot fill the table.
	MaxPATsPerUser = 100
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var (
	ErrPATNotFound  = errors.New("personal access token not found")
	ErrPATNameTaken = errors.New("a personal access token with this name already exists")
	ErrPATLimit     = fmt.Errorf("you have %d personal access tokens, the most allowed; revoke one first", MaxPATsPerUser)
)

// PAT is a token's stored record. The token itself is never kept.
type PAT struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Name       string
	Prefix     string
	Scopes     []Scope
	ExpiresAt  *time.Time
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// Allows reports whether the token's scopes include s.
func (p PAT) Allows(s Scope) bool { return slices.Contains(p.Scopes, s) }

// NewPAT is a token to store: its hash and what the list shows.
type NewPAT struct {
	UserID    uuid.UUID
	Name      string
	Hash      []byte
	Prefix    string
	Scopes    []Scope
	ExpiresAt *time.Time
}

// PATStore manages a user's tokens. PostgresStore is the real one.
type PATStore interface {
	// CreatePAT stores the token. ErrPATNameTaken, ErrPATLimit.
	CreatePAT(ctx context.Context, p NewPAT) (PAT, error)
	// ListPATs returns the user's tokens, newest first.
	ListPATs(ctx context.Context, userID uuid.UUID) ([]PAT, error)
	// DeletePAT revokes one of the user's tokens. ErrPATNotFound, also for
	// another user's token.
	DeletePAT(ctx context.Context, userID, id uuid.UUID) error
}

// PATVerifier finds the token behind a request. PostgresStore is the real one.
type PATVerifier interface {
	// FindUsablePAT returns the token with this hash and its user, only when
	// the token has not expired, the user is active, and the token was made
	// after the user was last disabled. ErrPATNotFound otherwise.
	FindUsablePAT(ctx context.Context, hash []byte) (PAT, User, error)
	// TouchPAT records a use, at most once a minute per token.
	TouchPAT(ctx context.Context, id uuid.UUID) error
}

// PATManager is both: what auth-svc's handler needs.
type PATManager interface {
	PATStore
	PATVerifier
}

// IsPAT reports whether s has the shape of a PAT. It does not say whether
// the token exists.
func IsPAT(s string) bool {
	secret, ok := strings.CutPrefix(s, patPrefix)
	if !ok || len(secret) != patSecretLen {
		return false
	}
	for i := 0; i < len(secret); i++ {
		if strings.IndexByte(base62, secret[i]) < 0 {
			return false
		}
	}
	return true
}

// HashPAT is the SHA-256 stored for a token.
func HashPAT(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// generatePAT returns a new random token.
func generatePAT() (string, error) {
	var b strings.Builder
	b.Grow(len(patPrefix) + patSecretLen)
	b.WriteString(patPrefix)
	buf := make([]byte, 64)
	for b.Len() < len(patPrefix)+patSecretLen {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate token: %w", err)
		}
		for _, c := range buf {
			// 248 = 4 × 62: dropping the rest keeps every character equally likely.
			if c < 248 && b.Len() < len(patPrefix)+patSecretLen {
				b.WriteByte(base62[c%62])
			}
		}
	}
	return b.String(), nil
}

// normalizeScopes checks the requested scopes and returns them sorted, with
// read added to write.
func normalizeScopes(in []Scope) ([]Scope, error) {
	if len(in) == 0 {
		return nil, errors.New("scopes must not be empty")
	}
	var read, write bool
	for _, s := range in {
		switch s {
		case ScopeRead:
			read = true
		case ScopeWrite:
			read, write = true, true
		default:
			return nil, fmt.Errorf("unknown scope %q: use read or write", s)
		}
	}
	out := []Scope{}
	if read {
		out = append(out, ScopeRead)
	}
	if write {
		out = append(out, ScopeWrite)
	}
	return out, nil
}

// normalizePATName trims the name and checks its length.
func normalizePATName(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch n := utf8.RuneCountInString(s); {
	case n == 0:
		return "", errors.New("name is required")
	case n > maxPATNameLen:
		return "", fmt.Errorf("name must be at most %d characters", maxPATNameLen)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", errors.New("name must not contain control characters")
	}
	return s, nil
}
