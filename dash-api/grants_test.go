package dashapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Every route of repo-access part 2 answers 404 below read and 403 below
// maintain, before it reads its body or looks anyone up.
func TestAccessRoutesLevels(t *testing.T) {
	h := newHarness(t, withRealAccess())
	carol := h.addUser("carol", "carol@example.com")
	carolToken := h.token(carol)
	team := h.users.addTeam("platform")
	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "", `{"visibility":"internal"}`},
		{http.MethodPut, "/access/users/carol", `{"level":"read"}`},
		{http.MethodDelete, "/access/users/carol", ""},
		{http.MethodPut, "/access/teams/" + team.String(), `{"level":"read"}`},
		{http.MethodDelete, "/access/teams/" + team.String(), ""},
	} {
		wantError(t, h.do(c.method, repoPath(c.path), h.bobToken, c.body),
			http.StatusForbidden, "maintain access to the repository is required")
		wantError(t, h.do(c.method, repoPath(c.path), carolToken, c.body), http.StatusNotFound, msgRepoNotFound)
	}
	wantStatus(t, h.get(repoPath("/access"), h.bobToken), http.StatusOK)
	wantError(t, h.get(repoPath("/access"), carolToken), http.StatusNotFound, msgRepoNotFound)
	if len(h.store.grants) != 1 || h.store.rows[h.repoID].Visibility != VisibilityPrivate {
		t.Fatalf("a refused call changed dash_api: %+v, %+v", h.store.grants, h.store.rows)
	}
}

// Repository answers carry the visibility from dash_api and the caller's
// level, on every path that returns one.
func TestRepositoryVisibilityAndPermission(t *testing.T) {
	h := newHarness(t, withRealAccess())

	body := decode(t, h.get(repoPath(""), h.adaToken))
	if body["visibility"] != "private" || body["permission"] != "maintain" {
		t.Fatalf("owner, no row: %v / %v", body["visibility"], body["permission"])
	}

	h.store.addRow(h.repo, VisibilityInternal)
	body = decode(t, h.get(repoPath(""), h.bobToken))
	if body["visibility"] != "internal" || body["permission"] != "read" {
		t.Fatalf("internal: %v / %v", body["visibility"], body["permission"])
	}
	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
	if body = decode(t, h.get(repoPath(""), h.bobToken)); body["permission"] != "write" {
		t.Fatalf("write grant: %v", body["permission"])
	}

	// Another owner's list: each row's level.
	other := ownedBy(h.ada.ID, "docs")
	h.repos.repos = append(h.repos.repos, other)
	h.store.addRow(other, VisibilityInternal)
	page := decode(t, h.get("/api/repos?owner=ada", h.bobToken))["repositories"].([]any)
	got := map[string][2]any{}
	for _, r := range page {
		m := r.(map[string]any)
		got[m["name"].(string)] = [2]any{m["visibility"], m["permission"]}
	}
	if got["billing-service"] != [2]any{"internal", "write"} || got["docs"] != [2]any{"internal", "read"} {
		t.Fatalf("other owner's list = %v", got)
	}

	// The caller's own list: maintain, the visibility from dash_api, private
	// for a repository without a row.
	noRow := ownedBy(h.ada.ID, "scratch")
	h.repos.list = func(*gitv1.ListRepositoriesRequest) (*gitv1.ListRepositoriesResponse, error) {
		return &gitv1.ListRepositoriesResponse{Repositories: []*gitv1.Repository{h.repo, noRow}}, nil
	}
	page = decode(t, h.get("/api/repos", h.adaToken))["repositories"].([]any)
	if a, b := page[0].(map[string]any), page[1].(map[string]any); a["visibility"] != "internal" || b["visibility"] != "private" ||
		a["permission"] != "maintain" || b["permission"] != "maintain" {
		t.Fatalf("own list = %v", page)
	}
	h.store.setFail(errors.New("database down"))
	wantStatus(t, h.get("/api/repos", h.adaToken), http.StatusServiceUnavailable)
}

// POST /repos takes a visibility, private by default; when its row cannot
// be written the repository is private, and the answer says so.
func TestCreateRepositoryVisibility(t *testing.T) {
	h := newHarness(t)
	h.repos.create = func(req *gitv1.CreateRepositoryRequest) (*gitv1.CreateRepositoryResponse, error) {
		repo := ownedBy(h.ada.ID, req.GetName())
		repo.Id = uuid.NewString()
		repo.CreatedAt, repo.UpdatedAt = timestamppb.Now(), timestamppb.Now()
		return &gitv1.CreateRepositoryResponse{Repository: repo}, nil
	}
	create := func(body string) map[string]any {
		t.Helper()
		rec := h.do(http.MethodPost, "/api/repos", h.adaToken, body)
		wantStatus(t, rec, http.StatusCreated)
		return decode(t, rec)
	}

	b := create(`{"name":"open","visibility":"internal"}`)
	if b["visibility"] != "internal" || b["permission"] != "maintain" {
		t.Fatalf("internal: %v", b)
	}
	if row, _ := h.store.row(uuid.MustParse(b["id"].(string))); row.Visibility != VisibilityInternal {
		t.Fatalf("row = %+v", row)
	}
	if b = create(`{"name":"closed"}`); b["visibility"] != "private" {
		t.Fatalf("default: %v", b["visibility"])
	}

	h.store.setFail(errors.New("database down"))
	if b = create(`{"name":"lost","visibility":"internal"}`); b["visibility"] != "private" {
		t.Fatalf("row not written, but the answer says %v", b["visibility"])
	}
}

// PATCH sets the visibility, writing the row of a repository that has none.
func TestUpdateRepository(t *testing.T) {
	h := newHarness(t, withRealAccess())
	patch := func(token, body string) map[string]any {
		t.Helper()
		rec := h.do(http.MethodPatch, repoPath(""), token, body)
		wantStatus(t, rec, http.StatusOK)
		return decode(t, rec)
	}

	// No row yet: bob cannot read; making it internal opens it to him.
	wantStatus(t, h.get(repoPath(""), h.bobToken), http.StatusNotFound)
	if b := patch(h.adaToken, `{"visibility":"internal"}`); b["visibility"] != "internal" || b["permission"] != "maintain" || b["name"] != "billing-service" {
		t.Fatalf("patch = %v", b)
	}
	if row, ok := h.store.row(h.repoID); !ok || row.Visibility != VisibilityInternal || row.LowerName != "billing-service" || row.OwnerID != h.ada.ID {
		t.Fatalf("row = %+v, %v", row, ok)
	}
	if b := decode(t, h.get(repoPath(""), h.bobToken)); b["permission"] != "read" {
		t.Fatalf("bob after internal: %v", b)
	}

	// Nothing to change: the repository as it is.
	if b := patch(h.adaToken, `{}`); b["visibility"] != "internal" {
		t.Fatalf("empty patch = %v", b)
	}

	// A maintainer by grant may change it too; private closes it again.
	h.store.grantUser(h.repo, h.bob.ID, LevelMaintain)
	if b := patch(h.bobToken, `{"visibility":"private"}`); b["visibility"] != "private" || b["permission"] != "maintain" {
		t.Fatalf("bob's patch = %v", b)
	}
	carol := h.addUser("carol", "carol@example.com")
	wantStatus(t, h.get(repoPath(""), h.token(carol)), http.StatusNotFound)

	for _, body := range []string{`{"description":"x"}`, `{"visibility":"internal"}{}`, ``, `{"visibility":1}`} {
		wantError(t, h.do(http.MethodPatch, repoPath(""), h.adaToken, body), http.StatusBadRequest, "invalid request body")
	}
	for _, v := range []string{"public", "", "Internal"} {
		wantError(t, h.do(http.MethodPatch, repoPath(""), h.adaToken, `{"visibility":"`+v+`"}`), http.StatusBadRequest, msgBadVisibility)
	}

	h.store.setFail(errors.New("database down"))
	wantStatus(t, h.do(http.MethodPatch, repoPath(""), h.adaToken, `{"visibility":"internal"}`), http.StatusServiceUnavailable)
	wantStatus(t, h.do(http.MethodPatch, repoPath(""), h.adaToken, `{}`), http.StatusServiceUnavailable)
}

// GET …/access lists the owner and the grants by name; a grant of a user or
// team auth-svc no longer knows is left out and deleted.
func TestGetAccess(t *testing.T) {
	h := newHarness(t, withRealAccess())

	// Empty lists, not null; the owner without a row.
	rec := h.get(repoPath("/access"), h.adaToken)
	wantStatus(t, rec, http.StatusOK)
	assertJSON(t, decode(t, rec), map[string]any{
		"owner":      map[string]any{"id": h.ada.ID.String(), "username": "ada"},
		"visibility": "private",
		"users":      []any{},
		"teams":      []any{},
	})

	carol := h.addUser("carol", "carol@example.com")
	gone := h.addUser("gone", "gone@example.com")
	platform, apps, deleted := h.users.addTeam("platform"), h.users.addTeam("Apps"), h.users.addTeam("old")
	h.store.addRow(h.repo, VisibilityInternal)
	h.store.grantUser(h.repo, carol.ID, LevelRead)
	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
	h.store.grantUser(h.repo, gone.ID, LevelWrite)
	h.store.grantTeam(h.repo, platform, LevelMaintain)
	h.store.grantTeam(h.repo, apps, LevelRead)
	h.store.grantTeam(h.repo, deleted, LevelWrite)
	h.users.deleteUser(gone.ID)
	h.users.deleteTeam(deleted)

	rec = h.get(repoPath("/access"), h.bobToken)
	wantStatus(t, rec, http.StatusOK)
	assertJSON(t, decode(t, rec), map[string]any{
		"owner":      map[string]any{"id": h.ada.ID.String(), "username": "ada"},
		"visibility": "internal",
		"users": []any{
			map[string]any{"user": map[string]any{"id": h.bob.ID.String(), "username": "bob"}, "level": "write"},
			map[string]any{"user": map[string]any{"id": carol.ID.String(), "username": "carol"}, "level": "read"},
		},
		"teams": []any{
			map[string]any{"team": map[string]any{"id": apps.String(), "name": "Apps"}, "level": "read"},
			map[string]any{"team": map[string]any{"id": platform.String(), "name": "platform"}, "level": "maintain"},
		},
	})
	if _, ok := h.store.grant(h.repoID, Subject{UserID: gone.ID}); ok {
		t.Error("grant of a deleted user kept")
	}
	if _, ok := h.store.grant(h.repoID, Subject{TeamID: deleted}); ok {
		t.Error("grant of a deleted team kept")
	}

	h.users.teamsFail = errors.New("database down")
	wantStatus(t, h.get(repoPath("/access"), h.adaToken), http.StatusServiceUnavailable)
	h.users.teamsFail = nil
	h.store.setFail(errors.New("database down"))
	wantStatus(t, h.get(repoPath("/access"), h.adaToken), http.StatusServiceUnavailable)
}

// PUT and DELETE …/access/users/{username}.
func TestUserGrants(t *testing.T) {
	h := newHarness(t, withRealAccess())
	carol := h.addUser("carol", "carol@example.com")
	carolToken := h.token(carol)
	put := func(token, name, body string) *httptest.ResponseRecorder {
		return h.do(http.MethodPut, repoPath("/access/users/"+name), token, body)
	}

	// The first grant writes the row, private, and opens the repository to
	// carol only.
	rec := put(h.adaToken, "Carol", `{"level":"read"}`)
	wantStatus(t, rec, http.StatusCreated)
	assertJSON(t, decode(t, rec), map[string]any{
		"user":  map[string]any{"id": carol.ID.String(), "username": "carol"},
		"level": "read",
	})
	if row, ok := h.store.row(h.repoID); !ok || row.Visibility != VisibilityPrivate {
		t.Fatalf("row = %+v, %v", row, ok)
	}
	if g, _ := h.store.grant(h.repoID, Subject{UserID: carol.ID}); g.level != LevelRead || g.grantedBy != h.ada.ID {
		t.Fatalf("grant = %+v", g)
	}
	if b := decode(t, h.get(repoPath(""), carolToken)); b["permission"] != "read" {
		t.Fatalf("carol = %v", b)
	}
	wantStatus(t, h.get(repoPath(""), h.bobToken), http.StatusNotFound)

	// Again: 200, the level changes. Carol as maintainer may grant too.
	wantStatus(t, put(h.adaToken, "carol", `{"level":"maintain"}`), http.StatusOK)
	wantStatus(t, put(h.adaToken, "carol", `{"level":"maintain"}`), http.StatusOK)
	wantStatus(t, put(carolToken, "bob", `{"level":"write"}`), http.StatusCreated)
	if g, _ := h.store.grant(h.repoID, Subject{UserID: h.bob.ID}); g.level != LevelWrite || g.grantedBy != carol.ID {
		t.Fatalf("bob's grant = %+v", g)
	}

	// The owner is not a grant.
	wantError(t, put(carolToken, "ada", `{"level":"read"}`), http.StatusBadRequest, msgOwnerGrant)
	wantError(t, h.do(http.MethodDelete, repoPath("/access/users/ada"), carolToken, ""), http.StatusBadRequest, msgOwnerRevoke)

	wantError(t, put(h.adaToken, "nobody", `{"level":"read"}`), http.StatusNotFound, msgUserNotFound)
	wantError(t, put(h.adaToken, "a-name-far-longer-than-any-username-can-be", `{"level":"read"}`), http.StatusNotFound, msgUserNotFound)
	for _, l := range []string{"none", "admin", "", "Read"} {
		wantError(t, put(h.adaToken, "carol", `{"level":"`+l+`"}`), http.StatusBadRequest, msgBadLevel)
	}
	for _, body := range []string{`{"level":"read","until":"x"}`, ``, `{"level":"read"}{}`} {
		wantError(t, put(h.adaToken, "carol", body), http.StatusBadRequest, "invalid request body")
	}

	// DELETE: 204, then the grant is gone; a second time 404.
	wantStatus(t, h.do(http.MethodDelete, repoPath("/access/users/bob"), h.adaToken, ""), http.StatusNoContent)
	wantStatus(t, h.get(repoPath(""), h.bobToken), http.StatusNotFound)
	wantError(t, h.do(http.MethodDelete, repoPath("/access/users/bob"), h.adaToken, ""), http.StatusNotFound, msgGrantNotFound)
	wantError(t, h.do(http.MethodDelete, repoPath("/access/users/nobody"), h.adaToken, ""), http.StatusNotFound, msgUserNotFound)

	// A maintainer may drop their own grant; then they are out.
	wantStatus(t, h.do(http.MethodDelete, repoPath("/access/users/carol"), carolToken, ""), http.StatusNoContent)
	wantStatus(t, h.get(repoPath(""), carolToken), http.StatusNotFound)

	h.store.setFail(errors.New("database down"))
	wantStatus(t, put(h.adaToken, "bob", `{"level":"read"}`), http.StatusServiceUnavailable)
	wantStatus(t, h.do(http.MethodDelete, repoPath("/access/users/bob"), h.adaToken, ""), http.StatusServiceUnavailable)
}

// PUT and DELETE …/access/teams/{team_id}.
func TestTeamGrants(t *testing.T) {
	h := newHarness(t, withRealAccess())
	team := h.users.addTeam("platform")
	h.users.joinTeam(h.bob.ID, team)
	path := repoPath("/access/teams/" + team.String())

	rec := h.do(http.MethodPut, path, h.adaToken, `{"level":"write"}`)
	wantStatus(t, rec, http.StatusCreated)
	assertJSON(t, decode(t, rec), map[string]any{
		"team":  map[string]any{"id": team.String(), "name": "platform"},
		"level": "write",
	})
	if b := decode(t, h.get(repoPath(""), h.bobToken)); b["permission"] != "write" {
		t.Fatalf("member = %v", b)
	}
	wantStatus(t, h.do(http.MethodPut, path, h.adaToken, `{"level":"read"}`), http.StatusOK)
	if g, _ := h.store.grant(h.repoID, Subject{TeamID: team}); g.level != LevelRead {
		t.Fatalf("grant = %+v", g)
	}

	wantError(t, h.do(http.MethodPut, repoPath("/access/teams/"+uuid.NewString()), h.adaToken, `{"level":"read"}`), http.StatusNotFound, msgTeamNotFound)
	wantError(t, h.do(http.MethodPut, repoPath("/access/teams/platform"), h.adaToken, `{"level":"read"}`), http.StatusNotFound, msgTeamNotFound)
	wantError(t, h.do(http.MethodPut, path, h.adaToken, `{"level":"owner"}`), http.StatusBadRequest, msgBadLevel)

	// A deleted team's grant can still be removed.
	h.users.deleteTeam(team)
	wantStatus(t, h.do(http.MethodDelete, path, h.adaToken, ""), http.StatusNoContent)
	wantError(t, h.do(http.MethodDelete, path, h.adaToken, ""), http.StatusNotFound, msgGrantNotFound)
	wantError(t, h.do(http.MethodDelete, repoPath("/access/teams/x"), h.adaToken, ""), http.StatusNotFound, msgTeamNotFound)

	other := h.users.addTeam("apps")
	h.users.teamsFail = errors.New("database down")
	wantStatus(t, h.do(http.MethodPut, repoPath("/access/teams/"+other.String()), h.adaToken, `{"level":"read"}`), http.StatusServiceUnavailable)
}
