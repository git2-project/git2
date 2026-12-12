package dashapi

import (
	"errors"
	"net/http"
	"testing"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	"github.com/google/uuid"
)

// Access gives the highest of owner, direct grant, team grant and internal
// visibility (docs/design/repo-access-v0.md, "How a user gets a level").
func TestAccessLevel(t *testing.T) {
	h := newHarness(t)
	a := NewAccess(h.store, h.users)
	team, otherTeam := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	h.users.joinTeam(h.bob.ID, team)
	carol := h.addUser("carol", "carol@example.com")

	newRepo := func(vis Visibility) uuid.UUID {
		r := ownedBy(h.ada.ID, uuid.NewString())
		h.store.addRow(r, vis)
		return uuid.MustParse(r.GetId())
	}
	noRow := uuid.Must(uuid.NewV7())
	private, internal := newRepo(VisibilityPrivate), newRepo(VisibilityInternal)
	direct, viaTeam, both := newRepo(VisibilityPrivate), newRepo(VisibilityPrivate), newRepo(VisibilityInternal)
	grant := func(id uuid.UUID, user, teamID uuid.UUID, l Level) {
		h.store.grants = append(h.store.grants, memGrant{repoID: id, userID: user, teamID: teamID, level: l})
	}
	grant(direct, h.bob.ID, uuid.Nil, LevelWrite)
	grant(viaTeam, uuid.Nil, team, LevelMaintain)
	grant(viaTeam, uuid.Nil, otherTeam, LevelRead)
	grant(both, h.bob.ID, uuid.Nil, LevelRead)
	grant(both, uuid.Nil, team, LevelWrite)

	for _, c := range []struct {
		name   string
		user   uuid.UUID
		repoID uuid.UUID
		want   Level
	}{
		{"owner, even without a row", h.ada.ID, noRow, LevelMaintain},
		{"no row is private", h.bob.ID, noRow, LevelNone},
		{"private", h.bob.ID, private, LevelNone},
		{"internal", carol.ID, internal, LevelRead},
		{"direct grant", h.bob.ID, direct, LevelWrite},
		{"someone else's grant", carol.ID, direct, LevelNone},
		{"team grant", h.bob.ID, viaTeam, LevelMaintain},
		{"highest of direct, team and internal", h.bob.ID, both, LevelWrite},
		{"not signed in", uuid.Nil, internal, LevelNone},
	} {
		got, err := a.Level(t.Context(), c.user, c.repoID, h.ada.ID)
		if err != nil || got != c.want {
			t.Errorf("%s: Level = %v, %v; want %v", c.name, got, err, c.want)
		}
	}

	// Faults are errors, never a level: callers answer 503.
	h.store.setFail(errors.New("database down"))
	if _, err := a.Level(t.Context(), h.bob.ID, direct, h.ada.ID); err == nil {
		t.Error("store fault: no error")
	}
	h.store.setFail(nil)
	h.users.teamsFail = errors.New("database down")
	if _, err := a.Level(t.Context(), h.bob.ID, direct, h.ada.ID); err == nil {
		t.Error("teams fault: no error")
	}
}

// Through the routes: a grant opens a repository, the level decides the
// route, and a fault is a 503.
func TestAccessThroughRoutes(t *testing.T) {
	h := newHarness(t, withRealAccess())
	wantError(t, h.get(repoPath(""), h.bobToken), http.StatusNotFound, msgRepoNotFound)

	h.store.addRow(h.repo, VisibilityPrivate)
	h.store.grantUser(h.repo, h.bob.ID, LevelWrite)
	wantStatus(t, h.get(repoPath(""), h.bobToken), http.StatusOK)
	wantError(t, h.do(http.MethodDelete, repoPath(""), h.bobToken, ""), http.StatusForbidden, "maintain access to the repository is required")

	h.store.setFail(errors.New("database down"))
	wantStatus(t, h.get(repoPath(""), h.bobToken), http.StatusServiceUnavailable)
	// The owner's level needs no query, so routes that read nothing else
	// from dash_api still work for them.
	h.refs.listTags = func(*gitv1.ListTagsRequest) (*gitv1.ListTagsResponse, error) {
		return &gitv1.ListTagsResponse{}, nil
	}
	wantStatus(t, h.get(repoPath("/tags"), h.adaToken), http.StatusOK)
	// A route that shows the visibility needs the store: 503, never a guess.
	wantStatus(t, h.get(repoPath(""), h.adaToken), http.StatusServiceUnavailable)
}
