package dashapi

import (
	"cmp"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// Who has access to a repository, and changing it (repo-access v0,
// "Contract changes"). Reading the list needs read; changing it needs
// maintain, which the routes check. Teams are addressed by id: their names
// change and auth-svc has no lookup by name.

const (
	msgUserNotFound  = "user not found"
	msgTeamNotFound  = "team not found"
	msgGrantNotFound = "grant not found"
	msgBadLevel      = "level must be read, write or maintain"
	msgOwnerGrant    = "the owner always has maintain access"
	msgOwnerRevoke   = "the owner's maintain access cannot be removed"
)

type teamRefJSON struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type userGrantJSON struct {
	User  userRefJSON `json:"user"`
	Level string      `json:"level"`
}

type teamGrantJSON struct {
	Team  teamRefJSON `json:"team"`
	Level string      `json:"level"`
}

type accessJSON struct {
	Owner      userRefJSON     `json:"owner"`
	Visibility string          `json:"visibility"`
	Users      []userGrantJSON `json:"users"`
	Teams      []teamGrantJSON `json:"teams"`
}

type putGrantRequest struct {
	Level string `json:"level"`
}

// getAccess answers GET /repos/{owner}/{repo}/access: the owner, the
// visibility, and the user and team grants, sorted by name. The route needs
// maintain, like every change to them. A grant whose user or team auth-svc
// no longer knows matches nobody; it is left out and deleted.
func (h *Handler) getAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info := repoFrom(ctx)
	vis, ok := h.visibility(w, r, info)
	if !ok {
		return
	}
	grants, err := h.deps.Store.ListGrants(ctx, info.ID)
	if err != nil {
		writeUnavailable(w, r, "list grants", err)
		return
	}
	out := accessJSON{
		Owner:      userRefJSON{ID: info.Owner.ID, Username: info.Owner.Username},
		Visibility: string(vis),
		Users:      []userGrantJSON{},
		Teams:      []teamGrantJSON{},
	}
	for _, g := range grants {
		if g.UserID != uuid.Nil {
			u, err := h.deps.Users.FindByID(ctx, g.UserID)
			switch {
			case errors.Is(err, authsvc.ErrNotFound):
				h.forgetGrant(r, info.ID, g.Subject)
			case err != nil:
				writeUnavailable(w, r, "find grant user", err)
				return
			default:
				out.Users = append(out.Users, userGrantJSON{User: userRefJSON{ID: u.ID, Username: u.Username}, Level: g.Level.String()})
			}
			continue
		}
		t, err := h.deps.Teams.FindTeam(ctx, g.TeamID)
		switch {
		case errors.Is(err, authsvc.ErrTeamNotFound):
			h.forgetGrant(r, info.ID, g.Subject)
		case err != nil:
			writeUnavailable(w, r, "find grant team", err)
			return
		default:
			out.Teams = append(out.Teams, teamGrantJSON{Team: teamRefJSON{ID: t.ID, Name: t.Name}, Level: g.Level.String()})
		}
	}
	slices.SortFunc(out.Users, func(a, b userGrantJSON) int { return strings.Compare(a.User.Username, b.User.Username) })
	slices.SortFunc(out.Teams, func(a, b teamGrantJSON) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Team.Name), strings.ToLower(b.Team.Name)), strings.Compare(a.Team.ID.String(), b.Team.ID.String()))
	})
	httpx.JSON(w, http.StatusOK, out)
}

// forgetGrant deletes a grant that matches nobody. Failing is harmless: it
// still matches nobody, and the next listing tries again.
func (h *Handler) forgetGrant(r *http.Request, repoID uuid.UUID, s Subject) {
	if err := h.deps.Store.DeleteGrant(r.Context(), repoID, s); err != nil && !errors.Is(err, ErrGrantNotFound) {
		slog.WarnContext(r.Context(), "forget grant of a deleted user or team", "repo_id", repoID, "err", err)
	}
}

// putUserGrant answers PUT /repos/{owner}/{repo}/access/users/{username}:
// 201 when the grant was added, 200 when its level changed or stayed, so
// repeating it is safe. The owner cannot be given a grant. A disabled user
// can: grants outlive disabling, as the design says.
func (h *Handler) putUserGrant(w http.ResponseWriter, r *http.Request) {
	level, ok := grantLevel(w, r)
	if !ok {
		return
	}
	user, ok := h.grantUser(w, r)
	if !ok {
		return
	}
	info := repoFrom(r.Context())
	if user.ID == info.Owner.ID {
		httpx.Error(w, http.StatusBadRequest, msgOwnerGrant)
		return
	}
	h.putGrant(w, r, info, Subject{UserID: user.ID}, level, userGrantJSON{
		User:  userRefJSON{ID: user.ID, Username: user.Username},
		Level: level.String(),
	})
}

// deleteUserGrant answers DELETE /repos/{owner}/{repo}/access/users/{username}.
// The owner's maintain does not come from a grant and cannot be removed.
func (h *Handler) deleteUserGrant(w http.ResponseWriter, r *http.Request) {
	user, ok := h.grantUser(w, r)
	if !ok {
		return
	}
	info := repoFrom(r.Context())
	if user.ID == info.Owner.ID {
		httpx.Error(w, http.StatusBadRequest, msgOwnerRevoke)
		return
	}
	h.deleteGrant(w, r, info, Subject{UserID: user.ID})
}

// putTeamGrant answers PUT /repos/{owner}/{repo}/access/teams/{team_id}, with
// putUserGrant's statuses.
func (h *Handler) putTeamGrant(w http.ResponseWriter, r *http.Request) {
	level, ok := grantLevel(w, r)
	if !ok {
		return
	}
	id, ok := teamID(w, r)
	if !ok {
		return
	}
	t, err := h.deps.Teams.FindTeam(r.Context(), id)
	switch {
	case errors.Is(err, authsvc.ErrTeamNotFound):
		httpx.Error(w, http.StatusNotFound, msgTeamNotFound)
		return
	case err != nil:
		writeUnavailable(w, r, "find team", err)
		return
	}
	h.putGrant(w, r, repoFrom(r.Context()), Subject{TeamID: t.ID}, level, teamGrantJSON{
		Team:  teamRefJSON{ID: t.ID, Name: t.Name},
		Level: level.String(),
	})
}

// deleteTeamGrant answers DELETE /repos/{owner}/{repo}/access/teams/{team_id}.
// The team need not exist any more, so a deleted team's grant can go too.
func (h *Handler) deleteTeamGrant(w http.ResponseWriter, r *http.Request) {
	id, ok := teamID(w, r)
	if !ok {
		return
	}
	h.deleteGrant(w, r, repoFrom(r.Context()), Subject{TeamID: id})
}

// putGrant writes the grant, and the repository's row first when it has
// none (it was private, so nothing opens by accident), then answers with
// body.
func (h *Handler) putGrant(w http.ResponseWriter, r *http.Request, info *repoInfo, s Subject, level Level, body any) {
	created, err := h.deps.Store.PutGrant(r.Context(), repoRow(info, VisibilityPrivate), Grant{
		Subject: s, Level: level, GrantedBy: authsvc.UserID(r.Context()),
	})
	if err != nil {
		writeUnavailable(w, r, "put grant", err)
		return
	}
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	httpx.JSON(w, code, body)
}

func (h *Handler) deleteGrant(w http.ResponseWriter, r *http.Request, info *repoInfo, s Subject) {
	err := h.deps.Store.DeleteGrant(r.Context(), info.ID, s)
	switch {
	case errors.Is(err, ErrGrantNotFound):
		httpx.Error(w, http.StatusNotFound, msgGrantNotFound)
	case err != nil:
		writeUnavailable(w, r, "delete grant", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// grantLevel decodes {"level": …}, or answers 400 and returns false.
func grantLevel(w http.ResponseWriter, r *http.Request) (Level, bool) {
	var req putGrantRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return LevelNone, false
	}
	level, ok := ParseLevel(req.Level)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, msgBadLevel)
	}
	return level, ok
}

// grantUser looks up {username}, or answers 404 or 503 and returns false.
// Usernames are stored lowercase.
func (h *Handler) grantUser(w http.ResponseWriter, r *http.Request) (authsvc.User, bool) {
	name := strings.ToLower(chi.URLParam(r, "username"))
	if name == "" || len(name) > maxOwnerLen {
		httpx.Error(w, http.StatusNotFound, msgUserNotFound)
		return authsvc.User{}, false
	}
	u, err := h.deps.Users.FindByUsername(r.Context(), name)
	switch {
	case errors.Is(err, authsvc.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, msgUserNotFound)
		return authsvc.User{}, false
	case err != nil:
		writeUnavailable(w, r, "find user", err)
		return authsvc.User{}, false
	}
	return u, true
}

// teamID reads {team_id}; one that is not a UUID names no team.
func teamID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "team_id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, msgTeamNotFound)
		return uuid.Nil, false
	}
	return id, true
}
