package dashapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
)

// fakePATs is a PATVerifier with fixed tokens.
type fakePATs map[string]authsvc.PAT

func (f fakePATs) FindUsablePAT(_ context.Context, hash []byte) (authsvc.PAT, authsvc.User, error) {
	for token, p := range f {
		if string(authsvc.HashPAT(token)) == string(hash) {
			return p, authsvc.User{ID: p.UserID, IsActive: true}, nil
		}
	}
	return authsvc.PAT{}, authsvc.User{}, authsvc.ErrPATNotFound
}

func (fakePATs) TouchPAT(context.Context, uuid.UUID) error { return nil }

func withPATs(p fakePATs) harnessOption { return func(d *Deps) { d.PATs = p } }

func patToken(c byte) string { return "git2_pat_" + strings.Repeat(string(c), 40) }

// Bilge's and Ceyda's #63 review: a token's scopes cap the level, so the
// owner's write token cannot do what needs maintain, such as deleting the
// repository. The session can.
func TestPATScopesCapTheLevel(t *testing.T) {
	read, write := patToken('r'), patToken('w')
	var h *harness
	pats := fakePATs{}
	h = newHarness(t, withPATs(pats))
	pats[read] = authsvc.PAT{ID: uuid.New(), UserID: h.ada.ID, Scopes: []authsvc.Scope{authsvc.ScopeRead}}
	pats[write] = authsvc.PAT{ID: uuid.New(), UserID: h.ada.ID, Scopes: []authsvc.Scope{authsvc.ScopeRead, authsvc.ScopeWrite}}

	deleted := false
	h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		deleted = true
		return &gitv1.DeleteRepositoryResponse{}, nil
	}

	for _, tok := range []string{read, write} {
		wantStatus(t, h.get(repoPath(""), tok), http.StatusOK)
	}
	wantError(t, h.do(http.MethodDelete, repoPath(""), write, ""), http.StatusForbidden, "maintain access to the repository is required")
	// A read token stops at the method rule, before the level.
	wantStatus(t, h.do(http.MethodDelete, repoPath(""), read, ""), http.StatusForbidden)
	if deleted {
		t.Fatal("a personal access token deleted the repository")
	}
	wantStatus(t, h.do(http.MethodDelete, repoPath(""), h.adaToken, ""), http.StatusNoContent)
}

func TestCapByScopes(t *testing.T) {
	if got := CapByScopes(context.Background(), LevelMaintain); got != LevelMaintain {
		t.Errorf("no token: %v, want maintain", got)
	}
}

// A repository's "permission" is the level the caller can use, so a PAT's
// answer says what its scopes allow, on every path that returns one: the
// caller's own list, another owner's list, one repository and a new one.
func TestPATScopesCapThePermission(t *testing.T) {
	read, write, bobWrite := patToken('r'), patToken('w'), patToken('b')
	pats := fakePATs{}
	h := newHarness(t, withPATs(pats), withRealAccess())
	pats[read] = authsvc.PAT{ID: uuid.New(), UserID: h.ada.ID, Scopes: []authsvc.Scope{authsvc.ScopeRead}}
	pats[write] = authsvc.PAT{ID: uuid.New(), UserID: h.ada.ID, Scopes: []authsvc.Scope{authsvc.ScopeRead, authsvc.ScopeWrite}}
	pats[bobWrite] = authsvc.PAT{ID: uuid.New(), UserID: h.bob.ID, Scopes: []authsvc.Scope{authsvc.ScopeRead, authsvc.ScopeWrite}}
	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelMaintain)
	h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		return &gitv1.ListRepositoriesResponse{Repositories: []*gitv1.Repository{h.repo}}, nil
	}
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		repo := ownedBy(h.ada.ID, req.GetName())
		repo.Id = uuid.NewString()
		return &gitv1.CreateRepositoryResponse{Repository: repo}, nil
	}
	first := func(path, token string) any {
		t.Helper()
		return decode(t, h.get(path, token))["repositories"].([]any)[0].(map[string]any)["permission"]
	}

	for token, want := range map[string]string{h.adaToken: "maintain", write: "write", read: "read"} {
		if got := first("/api/repos", token); got != want {
			t.Errorf("own list: permission %v, want %s", got, want)
		}
		if got := decode(t, h.get(repoPath(""), token))["permission"]; got != want {
			t.Errorf("repository: permission %v, want %s", got, want)
		}
	}
	for token, want := range map[string]string{h.bobToken: "maintain", bobWrite: "write"} {
		if got := first("/api/repos?owner=ada", token); got != want {
			t.Errorf("another owner's list: permission %v, want %s", got, want)
		}
	}
	rec := h.do(http.MethodPost, "/api/repos", write, `{"name":"made-with-a-token"}`)
	wantStatus(t, rec, http.StatusCreated)
	if got := decode(t, rec)["permission"]; got != "write" {
		t.Errorf("new repository: permission %v, want write", got)
	}
}
