package dashapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maxOwnerLen is the longest OwnerName of the contract.
const maxOwnerLen = 39

func userOwner(u authsvc.User) ownerJSON {
	return ownerJSON{ID: u.ID, Name: u.Username, Kind: "user"}
}

// caller looks the signed-in user up, or answers and returns false. As in
// authsvc.RequirePermission, an account that is gone or disabled is a 401
// and a fault is a 503, never a 401.
func (h *Handler) caller(w http.ResponseWriter, r *http.Request) (authsvc.User, bool) {
	u, err := h.deps.Users.FindByID(r.Context(), authsvc.UserID(r.Context()))
	switch {
	case errors.Is(err, authsvc.ErrNotFound), err == nil && !u.IsActive:
		httpx.Error(w, http.StatusUnauthorized, "account is not available")
		return authsvc.User{}, false
	case err != nil:
		writeUnavailable(w, r, "find caller", err)
		return authsvc.User{}, false
	}
	return u, true
}

type repositoryPageJSON struct {
	Repositories  []repositoryJSON `json:"repositories"`
	NextPageToken string           `json:"next_page_token,omitempty"`
}

// listRepositories answers GET /repos: one owner's repositories that the
// caller can read, sorted by name (FR-97). The owner defaults to the caller.
//
// The caller's own list comes from git-svc as it is: the owner can read
// every repository they own, so nothing is dropped, and git-svc's page token
// may go to them. Another owner's list comes from dash_api, with the access
// rule in the query and a page token of dash-api's own (listReadable).
// git-svc's tokens are not encrypted and name the last repository of their
// page, so one never reaches a caller for a list that was filtered.
func (h *Handler) listRepositories(w http.ResponseWriter, r *http.Request) {
	size, ok := pageSize(w, r)
	if !ok {
		return
	}
	name, ok := queryParam(w, r, "owner", maxOwnerLen)
	if !ok {
		return
	}
	me, ok := h.caller(w, r)
	if !ok {
		return
	}
	if name = strings.ToLower(name); name != "" && name != me.Username {
		owner, err := h.deps.Users.FindByUsername(r.Context(), name)
		switch {
		case errors.Is(err, authsvc.ErrNotFound):
			httpx.JSON(w, http.StatusOK, repositoryPageJSON{Repositories: []repositoryJSON{}})
		case err != nil:
			writeUnavailable(w, r, "find owner", err)
		default:
			h.listReadable(w, r, me, owner, size)
		}
		return
	}

	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Repos.ListRepositories(ctx, &gitv1.ListRepositoriesRequest{
		OwnerId:   me.ID.String(),
		PageSize:  size,
		PageToken: r.URL.Query().Get("page_token"),
	})
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	// The owner has maintain on each; the visibility comes from dash_api.
	ids := make([]uuid.UUID, 0, len(resp.GetRepositories()))
	for _, repo := range resp.GetRepositories() {
		if id, err := uuid.Parse(repo.GetId()); err == nil {
			ids = append(ids, id)
		}
	}
	vis, err := h.deps.Store.Visibilities(r.Context(), ids)
	if err != nil {
		writeUnavailable(w, r, "list repositories", err)
		return
	}
	page := repositoryPageJSON{Repositories: []repositoryJSON{}, NextPageToken: resp.GetNextPageToken()}
	for _, repo := range resp.GetRepositories() {
		v := VisibilityPrivate
		if id, err := uuid.Parse(repo.GetId()); err == nil {
			v = vis[id]
		}
		page.Repositories = append(page.Repositories, toRepository(repo, userOwner(me), h.deps.ExternalURL, v, CapByScopes(r.Context(), LevelMaintain)))
	}
	httpx.JSON(w, http.StatusOK, page)
}

type createRepositoryRequest struct {
	Owner         *string `json:"owner"`
	Name          string  `json:"name"`
	Description   *string `json:"description"`
	DefaultBranch *string `json:"default_branch"`
	Visibility    *string `json:"visibility"`
}

// createRepository answers POST /repos. The caller creates under their own
// name; organizations come later. git-svc owns the name rules (FR-25): its
// INVALID_ARGUMENT is a 400 and ALREADY_EXISTS a 409, with its message.
func (h *Handler) createRepository(w http.ResponseWriter, r *http.Request) {
	var req createRepositoryRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	me, ok := h.caller(w, r)
	if !ok {
		return
	}
	if req.Owner != nil && strings.ToLower(*req.Owner) != me.Username {
		httpx.Error(w, http.StatusForbidden, "repositories can only be created under your own name")
		return
	}
	vis := VisibilityPrivate
	if req.Visibility != nil {
		if vis, ok = ParseVisibility(*req.Visibility); !ok {
			httpx.Error(w, http.StatusBadRequest, msgBadVisibility)
			return
		}
	}

	ctx, cancel := rpcContext(r)
	defer cancel()
	resp, err := h.deps.Repos.CreateRepository(ctx, &gitv1.CreateRepositoryRequest{
		OwnerId:       me.ID.String(),
		Name:          req.Name,
		DefaultBranch: req.DefaultBranch,
		Description:   req.Description,
	})
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	vis = h.recordRepository(r, resp.GetRepository(), vis)
	httpx.JSON(w, http.StatusCreated, toRepository(resp.GetRepository(), userOwner(me), h.deps.ExternalURL, vis, CapByScopes(r.Context(), LevelMaintain)))
}

// recordRepository adds the dash_api row of a repository git-svc has just
// created, with the chosen visibility, and returns the visibility the
// repository really has. When the row cannot be written the repository
// exists without one: it counts as private, so only its owner can use it,
// and nothing becomes readable by accident. The create still succeeds, the
// answer says private, and the fault is logged.
func (h *Handler) recordRepository(r *http.Request, repo *gitv1.Repository, vis Visibility) Visibility {
	ctx, cancel := rowContext(r)
	defer cancel()
	id, ownerID, err := repoIDs(repo)
	if err == nil {
		err = h.deps.Store.PutRepository(ctx, RepoRow{
			ID: id, OwnerID: ownerID, LowerName: strings.ToLower(repo.GetName()), Visibility: vis,
		})
	}
	if err != nil {
		slog.ErrorContext(ctx, "record repository; it stays private until its row is written",
			"repo_id", repo.GetId(), "err", err)
		return VisibilityPrivate
	}
	return vis
}

// deleteRepository answers DELETE /repos/{owner}/{repo}; the route needs
// maintain (FR-26). Dash asks for the name to be typed back before it calls
// this. git-svc frees the name at once.
func (h *Handler) deleteRepository(w http.ResponseWriter, r *http.Request) {
	info := repoFrom(r.Context())
	ctx, cancel := rpcContext(r)
	defer cancel()
	_, err := h.deps.Repos.DeleteRepository(ctx, &gitv1.DeleteRepositoryRequest{Id: info.ID.String()})
	switch status.Code(err) {
	case codes.OK:
		h.forgetRepository(r, info.ID)
		w.WriteHeader(http.StatusNoContent)
	case codes.NotFound:
		// Deleted by another request since resolveRepo found it.
		h.forgetRepository(r, info.ID)
		httpx.Error(w, http.StatusNotFound, msgRepoNotFound)
	default:
		writeGitError(w, r, err)
	}
}

// forgetRepository drops the dash_api row and its grants once git-svc has
// deleted the repository. A row left behind is harmless: a new repository
// with the same name gets a new id, PutRepository replaces the old row, and
// listReadable skips rows git-svc does not know.
func (h *Handler) forgetRepository(r *http.Request, id uuid.UUID) {
	ctx, cancel := rowContext(r)
	defer cancel()
	if err := h.deps.Store.DeleteRepository(ctx, id); err != nil {
		slog.WarnContext(ctx, "forget deleted repository", "repo_id", id, "err", err)
	}
}

// rowWriteTimeout bounds the dash_api row write that follows a git-svc
// create or delete.
const rowWriteTimeout = 5 * time.Second

// rowContext is the context of that row write. Once git-svc has created or
// deleted the repository, a client that hangs up must not cancel the write
// that keeps dash_api in step, so the context drops the request's
// cancellation and deadline and gets its own short one. It keeps the
// request's values, so the log lines still carry the request id.
func rowContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), rowWriteTimeout)
}
