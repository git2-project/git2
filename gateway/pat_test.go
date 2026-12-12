package gateway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
)

// A well-formed token: git2_pat_ and 40 base62 characters.
var (
	apiWriteToken = "git2_pat_" + strings.Repeat("w", 40)
	apiReadToken  = "git2_pat_" + strings.Repeat("r", 40)
)

// fakePATs knows two tokens of one user.
type fakePATs struct{ user uuid.UUID }

func (f fakePATs) FindUsablePAT(_ context.Context, hash []byte) (authsvc.PAT, authsvc.User, error) {
	scopes := map[string][]authsvc.Scope{
		string(authsvc.HashPAT(apiWriteToken)): {authsvc.ScopeRead, authsvc.ScopeWrite},
		string(authsvc.HashPAT(apiReadToken)):  {authsvc.ScopeRead},
	}[string(hash)]
	if scopes == nil {
		return authsvc.PAT{}, authsvc.User{}, authsvc.ErrPATNotFound
	}
	return authsvc.PAT{ID: uuid.New(), UserID: f.user, Scopes: scopes}, authsvc.User{ID: f.user, IsActive: true}, nil
}

func (fakePATs) TouchPAT(context.Context, uuid.UUID) error { return nil }

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// /api takes PATs (FR-03), and a read-only one only for reads.
func TestAPIAcceptsPersonalAccessTokens(t *testing.T) {
	f := newFixture(t, func(d *Deps) { d.PATs = fakePATs{user: uuid.New()} })
	cases := []struct {
		name, method, token string
		want                int
	}{
		{"read token, GET", http.MethodGet, apiReadToken, http.StatusOK},
		{"read token, POST", http.MethodPost, apiReadToken, http.StatusForbidden},
		{"write token, POST", http.MethodPost, apiWriteToken, http.StatusOK},
		{"unknown token", http.MethodGet, "git2_pat_" + strings.Repeat("x", 40), http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(f.up.calls())
			rec := f.do(t, c.method, "/api/repos", bearer(c.token))
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
			reached := len(f.up.calls()) > before
			if reached != (c.want == http.StatusOK) {
				t.Fatalf("reached git2 core: %v, want %v", reached, c.want == http.StatusOK)
			}
		})
	}
}

// Without a verifier the gateway refuses PATs with 403, never 401: the
// client must not drop a token that may be valid.
func TestAPIWithoutPATVerifierRefusesTokensWith403(t *testing.T) {
	f := newFixture(t)
	if rec := f.do(t, http.MethodGet, "/api/repos", bearer(apiReadToken)); rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if n := len(f.up.calls()); n != 0 {
		t.Fatalf("git2 core got %d requests", n)
	}
}
