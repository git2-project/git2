package dashapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func ownedBy(owner uuid.UUID, name string) *gitv1.Repository {
	ts := timestamppb.New(time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	return &gitv1.Repository{
		Id: uuid.Must(uuid.NewV7()).String(), OwnerId: owner.String(), Name: name,
		DefaultBranch: "main", CreatedAt: ts, UpdatedAt: ts,
	}
}

func names(t *testing.T, body map[string]any) []string {
	t.Helper()
	var out []string
	for _, r := range body["repositories"].([]any) {
		out = append(out, r.(map[string]any)["full_name"].(string))
	}
	return out
}

func TestListRepositories(t *testing.T) {
	h := newHarness(t)
	var got *gitv1.ListRepositoriesRequest
	h.repos.list = func(req *gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		got = req
		return &gitv1.ListRepositoriesResponse{
			Repositories:  []*gitv1.Repository{h.repo, ownedBy(h.ada.ID, "web-shop")},
			NextPageToken: "next",
		}, nil
	}

	rec := h.get("/api/repos", h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got.GetOwnerId() != h.ada.ID.String() || got.GetPageSize() != 50 || got.GetPageToken() != "" {
		t.Fatalf("request = %v", got)
	}
	body := decode(t, rec)
	if n := names(t, body); strings.Join(n, ",") != "ada/billing-service,ada/web-shop" {
		t.Fatalf("repositories = %v", n)
	}
	if body["next_page_token"] != "next" {
		t.Fatalf("next_page_token = %v", body["next_page_token"])
	}
	assertJSON(t, body["repositories"].([]any)[0].(map[string]any), map[string]any{
		"id":             h.repoID.String(),
		"owner":          map[string]any{"id": h.ada.ID.String(), "name": "ada", "kind": "user"},
		"name":           "billing-service",
		"full_name":      "ada/billing-service",
		"description":    "Invoices and payments",
		"default_branch": "main",
		"clone_url":      "https://git2.example.com/ada/billing-service.git",
		"created_at":     "2026-11-01T10:00:00Z",
		"updated_at":     "2026-11-02T10:00:00Z",
		"visibility":     "private",
		"permission":     "maintain",
	})

	// Paging passes through; the owner's name is case-insensitive.
	wantStatus(t, h.get("/api/repos?owner=Ada&page_size=2&page_token=next", h.adaToken), http.StatusOK)
	if got.GetOwnerId() != h.ada.ID.String() || got.GetPageSize() != 2 || got.GetPageToken() != "next" {
		t.Fatalf("request = %v", got)
	}
}

func TestListRepositoriesEmptyHasNoToken(t *testing.T) {
	h := newHarness(t)
	h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		return &gitv1.ListRepositoriesResponse{}, nil
	}
	rec := h.get("/api/repos", h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if strings.TrimSpace(rec.Body.String()) != `{"repositories":[]}` {
		t.Fatalf("body = %s", rec.Body)
	}
}

// bobsRepos gives bob five repositories in git-svc: two ada can read
// through grants, one internal, one private, and one without a dash_api row
// (private too).
func bobsRepos(h *harness) (notes, wiki, docs, secret, norow *gitv1.Repository) {
	notes, wiki, docs = ownedBy(h.bob.ID, "notes"), ownedBy(h.bob.ID, "Wiki"), ownedBy(h.bob.ID, "docs")
	secret, norow = ownedBy(h.bob.ID, "secret-plans"), ownedBy(h.bob.ID, "old-project")
	h.repos.repos = append(h.repos.repos, notes, wiki, docs, secret, norow)
	h.store.addRow(notes, VisibilityPrivate)
	h.store.addRow(wiki, VisibilityInternal)
	h.store.addRow(docs, VisibilityPrivate)
	h.store.addRow(secret, VisibilityPrivate)
	h.store.grantUser(notes, h.ada.ID, LevelRead)
	team := uuid.Must(uuid.NewV7())
	h.users.joinTeam(h.ada.ID, team)
	h.store.grantTeam(docs, team, LevelWrite)
	// A grant to someone else gives ada nothing.
	h.store.grantUser(secret, h.addUser("carol", "carol@example.com").ID, LevelMaintain)
	return notes, wiki, docs, secret, norow
}

// Another owner's list comes from dash_api with the access rule in the
// query, never from git-svc's list, and an unknown owner's is empty (FR-97).
func TestListRepositoriesOfAnotherOwner(t *testing.T) {
	h := newHarness(t, withRealAccess())
	bobsRepos(h)
	h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		t.Error("ListRepositories called for another owner")
		return nil, status.Error(codes.Internal, "unexpected")
	}

	rec := h.get("/api/repos?owner=Bob", h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	body := decode(t, rec)
	if n := names(t, body); strings.Join(n, ",") != "bob/docs,bob/notes,bob/Wiki" {
		t.Fatalf("repositories = %v, want docs, notes and Wiki by lower-cased name", n)
	}
	if _, ok := body["next_page_token"]; ok {
		t.Fatalf("next_page_token = %v on the last page", body["next_page_token"])
	}
	if got := body["repositories"].([]any)[0].(map[string]any)["owner"]; !jsonEqual(got, map[string]any{"id": h.bob.ID.String(), "name": "bob", "kind": "user"}) {
		t.Fatalf("owner = %v", got)
	}

	// Someone with no grant sees only the internal one; an unknown owner
	// answers exactly what an owner with nothing readable would.
	dave := h.token(h.addUser("dave", "dave@example.com"))
	if n := names(t, decode(t, h.get("/api/repos?owner=bob", dave))); strings.Join(n, ",") != "bob/Wiki" {
		t.Fatalf("dave's list = %v, want bob/Wiki", n)
	}
	rec = h.get("/api/repos?owner=nobody", h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"repositories":[]}` {
		t.Fatalf("unknown owner = %s", got)
	}
}

// Another owner's list pages with dash-api's own token, which names only a
// repository the caller could read.
func TestListRepositoriesOfAnotherOwnerPages(t *testing.T) {
	h := newHarness(t, withRealAccess())
	bobsRepos(h)

	var all []string
	path := "/api/repos?owner=bob&page_size=1"
	for range 5 {
		rec := h.get(path, h.adaToken)
		wantStatus(t, rec, http.StatusOK)
		body := decode(t, rec)
		all = append(all, names(t, body)...)
		tok, _ := body["next_page_token"].(string)
		if tok == "" {
			break
		}
		if !strings.HasPrefix(tok, readableTokenPrefix) {
			t.Fatalf("token %q is not dash-api's", tok)
		}
		after, _ := decodeReadableToken(tok)
		if after != "docs" && after != "notes" {
			t.Fatalf("token names %q, want a repository ada can read", after)
		}
		path = "/api/repos?owner=bob&page_size=1&page_token=" + tok
	}
	if strings.Join(all, ",") != "bob/docs,bob/notes,bob/Wiki" {
		t.Fatalf("pages = %v", all)
	}

	// A git-svc token, or anything else, is refused for another owner's list.
	gitToken := base64.RawURLEncoding.EncodeToString([]byte(`{"n":"notes"}`))
	for _, tok := range []string{gitToken, "r1.!!!", "r1." + base64.RawURLEncoding.EncodeToString([]byte(`{"a":""}`))} {
		wantError(t, h.get("/api/repos?owner=bob&page_token="+tok, h.adaToken), http.StatusBadRequest, "page_token is invalid")
	}
}

// A row git-svc does not know, or knows under another owner, is left out of
// the page, but the row stays in dash_api: a wrong NOT_FOUND from git-svc
// must not cost a repository its grants.
func TestListRepositoriesSkipsStaleRows(t *testing.T) {
	h := newHarness(t, withRealAccess())
	_, wiki, _, _, _ := bobsRepos(h)
	gone := ownedBy(h.bob.ID, "gone")
	h.store.addRow(gone, VisibilityInternal)
	moved := ownedBy(h.bob.ID, "moved")
	h.store.addRow(moved, VisibilityInternal)
	movedElsewhere := ownedBy(h.ada.ID, "moved")
	movedElsewhere.Id = moved.GetId()
	h.repos.repos = append(h.repos.repos, movedElsewhere)

	rec := h.get("/api/repos?owner=bob", h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	if n := names(t, decode(t, rec)); strings.Join(n, ",") != "bob/docs,bob/notes,bob/Wiki" {
		t.Fatalf("repositories = %v", n)
	}
	for _, r := range []*gitv1.Repository{gone, moved, wiki} {
		if _, ok := h.store.row(uuid.MustParse(r.GetId())); !ok {
			t.Errorf("row of %s was dropped from dash_api", r.GetName())
		}
	}
}

// The caller's own list is git-svc's, unfiltered: the owner reads every
// repository they own, rows or not, and pages with git-svc's tokens.
func TestListRepositoriesOwnPassesGitSvcThrough(t *testing.T) {
	h := newHarness(t, withRealAccess())
	_, _, _, _, norow := bobsRepos(h)
	h.repos.list = func(req *gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		if req.GetOwnerId() != h.bob.ID.String() || req.GetPageToken() != "git-svc-token" {
			t.Errorf("request = %v", req)
		}
		return &gitv1.ListRepositoriesResponse{Repositories: []*gitv1.Repository{norow}, NextPageToken: "git-svc-next"}, nil
	}
	rec := h.get("/api/repos?page_token=git-svc-token", h.bobToken)
	wantStatus(t, rec, http.StatusOK)
	body := decode(t, rec)
	if n := names(t, body); strings.Join(n, ",") != "bob/old-project" {
		t.Fatalf("repositories = %v", n)
	}
	if body["next_page_token"] != "git-svc-next" {
		t.Fatalf("next_page_token = %v", body["next_page_token"])
	}
}

func TestListRepositoriesBadInput(t *testing.T) {
	h := newHarness(t)
	h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		return nil, status.Error(codes.InvalidArgument, "page_token is invalid")
	}
	wantError(t, h.get("/api/repos?page_size=0", h.adaToken), http.StatusBadRequest, "page_size must be between 1 and 100")
	wantError(t, h.get("/api/repos?owner="+strings.Repeat("a", 40), h.adaToken), http.StatusBadRequest, "owner must be at most 39 bytes")
	wantError(t, h.get("/api/repos?page_token=bad", h.adaToken), http.StatusBadRequest, "page_token is invalid")
}

func TestListRepositoriesFaults(t *testing.T) {
	t.Run("user store", func(t *testing.T) {
		h := newHarness(t)
		h.users.setFail(errors.New("database down"))
		wantStatus(t, h.get("/api/repos", h.adaToken), http.StatusServiceUnavailable)
	})
	t.Run("git-svc", func(t *testing.T) {
		h := newHarness(t)
		h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
			return nil, status.Error(codes.Unavailable, "down")
		}
		wantError(t, h.get("/api/repos", h.adaToken), http.StatusServiceUnavailable, "git service unavailable")
	})
	t.Run("dash_api", func(t *testing.T) {
		h := newHarness(t, withRealAccess())
		bobsRepos(h)
		h.store.setFail(errors.New("database down"))
		wantStatus(t, h.get("/api/repos?owner=bob", h.adaToken), http.StatusServiceUnavailable)
	})
	t.Run("teams", func(t *testing.T) {
		h := newHarness(t, withRealAccess())
		bobsRepos(h)
		h.users.teamsFail = errors.New("database down")
		wantStatus(t, h.get("/api/repos?owner=bob", h.adaToken), http.StatusServiceUnavailable)
	})
	t.Run("git-svc lookup", func(t *testing.T) {
		h := newHarness(t, withRealAccess())
		bobsRepos(h)
		h.repos.get = func(*gitv1.GetRepositoryRequest) (*gitv1.GetRepositoryResponse, error) {
			return nil, status.Error(codes.Unavailable, "down")
		}
		wantError(t, h.get("/api/repos?owner=bob", h.adaToken), http.StatusServiceUnavailable, "git service unavailable")
	})
}

// A valid token for an account that is gone or disabled is a 401, as in
// authsvc.RequirePermission.
func TestRepositoriesCallerGone(t *testing.T) {
	h := newHarness(t)
	gone := h.token(h.addUser("carol", "carol@example.com"))
	h.users.users = h.users.users[:2]
	wantError(t, h.get("/api/repos", gone), http.StatusUnauthorized, "account is not available")

	h.users.users[0].IsActive = false
	wantError(t, h.do(http.MethodPost, "/api/repos", h.adaToken, `{"name":"x"}`), http.StatusUnauthorized, "account is not available")
}

func TestCreateRepository(t *testing.T) {
	h := newHarness(t)
	var got *gitv1.CreateRepositoryRequest
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		got = req
		repo := ownedBy(h.ada.ID, req.GetName())
		repo.Description = req.GetDescription()
		if req.DefaultBranch != nil {
			repo.DefaultBranch = req.GetDefaultBranch()
		}
		return &gitv1.CreateRepositoryResponse{Repository: repo}, nil
	}

	rec := h.do(http.MethodPost, "/api/repos", h.adaToken, `{"name":"web-shop"}`)
	wantStatus(t, rec, http.StatusCreated)
	// Unset fields stay unset, so git-svc applies its defaults.
	if got.GetOwnerId() != h.ada.ID.String() || got.GetName() != "web-shop" || got.DefaultBranch != nil || got.Description != nil {
		t.Fatalf("request = %v", got)
	}
	body := decode(t, rec)
	assertJSON(t, body, map[string]any{
		"id":             body["id"],
		"owner":          map[string]any{"id": h.ada.ID.String(), "name": "ada", "kind": "user"},
		"name":           "web-shop",
		"full_name":      "ada/web-shop",
		"description":    "",
		"default_branch": "main",
		"clone_url":      "https://git2.example.com/ada/web-shop.git",
		"created_at":     "2026-11-20T09:00:00Z",
		"updated_at":     "2026-11-20T09:00:00Z",
		"visibility":     "private",
		"permission":     "maintain",
	})

	rec = h.do(http.MethodPost, "/api/repos", h.adaToken,
		`{"owner":"Ada","name":"docs","description":"Handbook","default_branch":"trunk"}`)
	wantStatus(t, rec, http.StatusCreated)
	if got.GetDescription() != "Handbook" || got.GetDefaultBranch() != "trunk" {
		t.Fatalf("request = %v", got)
	}
	if b := decode(t, rec); b["default_branch"] != "trunk" || b["description"] != "Handbook" {
		t.Fatalf("body = %v", b)
	}
}

func TestCreateRepositoryErrors(t *testing.T) {
	h := newHarness(t)
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		switch req.GetName() {
		case "billing-service":
			return nil, status.Error(codes.AlreadyExists, "repository billing-service already exists")
		case "app.git":
			return nil, status.Error(codes.InvalidArgument, `name must not end with ".git"`)
		}
		return nil, status.Error(codes.Unavailable, "down")
	}
	post := func(body string) *httptest.ResponseRecorder {
		return h.do(http.MethodPost, "/api/repos", h.adaToken, body)
	}

	wantError(t, post(`{"name":"billing-service"}`), http.StatusConflict, "repository billing-service already exists")
	wantError(t, post(`{"name":"app.git"}`), http.StatusBadRequest, `name must not end with ".git"`)
	wantError(t, post(`{"name":"x"}`), http.StatusServiceUnavailable, "git service unavailable")
	for _, body := range []string{`{"name":"x","private":true}`, `{"name":`, `{"name":"x"}{}`, ``} {
		wantError(t, post(body), http.StatusBadRequest, "invalid request body")
	}
	// public is not in v0; git-svc is not asked.
	wantError(t, post(`{"name":"x","visibility":"public"}`), http.StatusBadRequest, "visibility must be private or internal")
	// Not under someone else's name; git-svc is not asked.
	h.repos.create = nil
	wantError(t, post(`{"owner":"bob","name":"x"}`), http.StatusForbidden, "repositories can only be created under your own name")
	wantStatus(t, h.do(http.MethodPost, "/api/repos", "", `{"name":"x"}`), http.StatusUnauthorized)
}

func TestDeleteRepository(t *testing.T) {
	h := newHarness(t)
	var got *gitv1.DeleteRepositoryRequest
	h.repos.del = func(req *gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		got = req
		return &gitv1.DeleteRepositoryResponse{}, nil
	}
	rec := h.do(http.MethodDelete, repoPath(""), h.adaToken, "")
	wantStatus(t, rec, http.StatusNoContent)
	if got.GetId() != h.repoID.String() {
		t.Fatalf("request = %v", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("body = %q, want empty", rec.Body)
	}
}

func TestDeleteRepositoryDenied(t *testing.T) {
	var h *harness
	h = newHarness(t, withAccess(levelFunc(func(userID, _, _ uuid.UUID) (Level, error) {
		if userID == h.bob.ID {
			return LevelWrite, nil
		}
		return LevelNone, nil
	})))
	h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		t.Fatal("DeleteRepository called")
		return nil, nil
	}
	// bob may write but not maintain; ada, here, may not even read.
	wantError(t, h.do(http.MethodDelete, repoPath(""), h.bobToken, ""), http.StatusForbidden, "maintain access to the repository is required")
	wantError(t, h.do(http.MethodDelete, repoPath(""), h.adaToken, ""), http.StatusNotFound, msgRepoNotFound)
}

func TestDeleteRepositoryGitErrors(t *testing.T) {
	h := newHarness(t)
	h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		return nil, status.Error(codes.NotFound, "repository 0192 not found")
	}
	// Deleted by another request in between: the same 404 as everywhere.
	wantError(t, h.do(http.MethodDelete, repoPath(""), h.adaToken, ""), http.StatusNotFound, msgRepoNotFound)

	h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	wantError(t, h.do(http.MethodDelete, repoPath(""), h.adaToken, ""), http.StatusServiceUnavailable, "git service unavailable")
}

// A new repository gets a private dash_api row under its lower-cased name;
// a row left by a deleted repository with that name goes, with its grants.
func TestCreateRepositoryRecordsRow(t *testing.T) {
	h := newHarness(t, withRealAccess())
	stale := ownedBy(h.ada.ID, "web-shop")
	h.store.addRow(stale, VisibilityInternal)
	h.store.grantUser(stale, h.bob.ID, LevelWrite)
	var created *gitv1.Repository
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		created = ownedBy(h.ada.ID, req.GetName())
		return &gitv1.CreateRepositoryResponse{Repository: created}, nil
	}

	wantStatus(t, h.do(http.MethodPost, "/api/repos", h.adaToken, `{"name":"Web-Shop"}`), http.StatusCreated)
	row, ok := h.store.row(uuid.MustParse(created.GetId()))
	if !ok {
		t.Fatal("no dash_api row")
	}
	if want := (RepoRow{ID: row.ID, OwnerID: h.ada.ID, LowerName: "web-shop", Visibility: VisibilityPrivate}); row != want {
		t.Fatalf("row = %+v, want %+v", row, want)
	}
	if _, ok := h.store.row(uuid.MustParse(stale.GetId())); ok {
		t.Fatal("the stale row is still there")
	}
	if ra, _ := h.store.RepoAccess(t.Context(), row.ID, h.bob.ID, nil); ra.Grant != LevelNone {
		t.Fatalf("bob's grant = %v, want none: grants of the old repository must not carry over", ra.Grant)
	}
}

// When the row cannot be written the repository still exists, private:
// the create succeeds and only the owner can use it.
func TestCreateRepositoryRowFault(t *testing.T) {
	h := newHarness(t, withRealAccess())
	var created *gitv1.Repository
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		created = ownedBy(h.ada.ID, req.GetName())
		h.repos.repos = append(h.repos.repos, created)
		return &gitv1.CreateRepositoryResponse{Repository: created}, nil
	}
	h.store.setFail(errors.New("database down"))
	wantStatus(t, h.do(http.MethodPost, "/api/repos", h.adaToken, `{"name":"web-shop"}`), http.StatusCreated)

	h.store.setFail(nil)
	wantStatus(t, h.get("/api/repos/ada/web-shop", h.adaToken), http.StatusOK)
	wantError(t, h.get("/api/repos/ada/web-shop", h.bobToken), http.StatusNotFound, msgRepoNotFound)
}

// Deleting a repository drops its row and grants, also when git-svc had
// already deleted it.
func TestDeleteRepositoryForgetsRow(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.NotFound} {
		t.Run(code.String(), func(t *testing.T) {
			h := newHarness(t, withRealAccess())
			h.store.addRow(h.repo, VisibilityInternal)
			h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
			h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
				if code != codes.OK {
					return nil, status.Error(code, "gone")
				}
				return &gitv1.DeleteRepositoryResponse{}, nil
			}
			h.do(http.MethodDelete, repoPath(""), h.adaToken, "")
			if _, ok := h.store.row(h.repoID); ok {
				t.Fatal("row is still there")
			}
		})
	}

	// git-svc refusing keeps the row.
	h := newHarness(t, withRealAccess())
	h.store.addRow(h.repo, VisibilityInternal)
	h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}
	wantStatus(t, h.do(http.MethodDelete, repoPath(""), h.adaToken, ""), http.StatusServiceUnavailable)
	if _, ok := h.store.row(h.repoID); !ok {
		t.Fatal("row dropped although the repository still exists")
	}
}

// A client that hangs up once git-svc has created or deleted the repository
// does not cancel the dash_api row write that follows.
func TestRowWriteOutlivesHangUp(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		h := newHarness(t, withRealAccess())
		var created *gitv1.Repository
		h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
			created = ownedBy(h.ada.ID, req.GetName())
			return &gitv1.CreateRepositoryResponse{Repository: created}, nil
		}
		ctx, hangUp := context.WithCancel(t.Context())
		h.store.beforeWrite = hangUp
		h.doContext(ctx, http.MethodPost, "/api/repos", h.adaToken, `{"name":"web-shop"}`)
		if ctx.Err() == nil {
			t.Fatal("the client did not hang up")
		}
		if _, ok := h.store.row(uuid.MustParse(created.GetId())); !ok {
			t.Fatal("no dash_api row: the hang-up cancelled the write")
		}
	})

	t.Run("delete", func(t *testing.T) {
		h := newHarness(t, withRealAccess())
		h.store.addRow(h.repo, VisibilityInternal)
		h.repos.del = func(*gitv1.DeleteRepositoryRequest) (*gitv1.DeleteRepositoryResponse, error) {
			return &gitv1.DeleteRepositoryResponse{}, nil
		}
		ctx, hangUp := context.WithCancel(t.Context())
		h.store.beforeWrite = hangUp
		h.doContext(ctx, http.MethodDelete, repoPath(""), h.adaToken, "")
		if ctx.Err() == nil {
			t.Fatal("the client did not hang up")
		}
		if _, ok := h.store.row(h.repoID); ok {
			t.Fatal("row is still there: the hang-up cancelled the delete")
		}
	})
}
