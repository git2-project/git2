package dashapi

import (
	"net/http"
	"strings"

	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
)

// getRepository answers GET /repos/{owner}/{repo} from what resolveRepo
// already found, plus the visibility from dash_api.
func (h *Handler) getRepository(w http.ResponseWriter, r *http.Request) {
	info := repoFrom(r.Context())
	vis, ok := h.visibility(w, r, info)
	if !ok {
		return
	}
	h.writeRepository(w, http.StatusOK, info, vis)
}

type updateRepositoryRequest struct {
	Visibility *string `json:"visibility"`
}

// updateRepository answers PATCH /repos/{owner}/{repo}; the route needs
// maintain. Only the visibility can change for now: description and default
// branch are git-svc's, and git.v1 has no UpdateRepository yet. A repository
// without a dash_api row gets one here. A missing field changes nothing.
func (h *Handler) updateRepository(w http.ResponseWriter, r *http.Request) {
	var req updateRepositoryRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	info := repoFrom(r.Context())
	if req.Visibility == nil {
		vis, ok := h.visibility(w, r, info)
		if ok {
			h.writeRepository(w, http.StatusOK, info, vis)
		}
		return
	}
	vis, ok := ParseVisibility(*req.Visibility)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, msgBadVisibility)
		return
	}
	if err := h.deps.Store.SetVisibility(r.Context(), repoRow(info, vis)); err != nil {
		writeUnavailable(w, r, "set visibility", err)
		return
	}
	h.writeRepository(w, http.StatusOK, info, vis)
}

const msgBadVisibility = "visibility must be private or internal"

// visibility reads the repository's visibility, or answers 503 and returns
// false.
func (h *Handler) visibility(w http.ResponseWriter, r *http.Request, info *repoInfo) (Visibility, bool) {
	vis, err := h.deps.Store.Visibilities(r.Context(), []uuid.UUID{info.ID})
	if err != nil {
		writeUnavailable(w, r, "read visibility", err)
		return "", false
	}
	return vis[info.ID], true
}

func (h *Handler) writeRepository(w http.ResponseWriter, code int, info *repoInfo, vis Visibility) {
	httpx.JSON(w, code, toRepository(info.Repo, userOwner(info.Owner), h.deps.ExternalURL, vis, info.Level))
}

// repoRow is the dash_api row of the repository a request is about.
func repoRow(info *repoInfo, vis Visibility) RepoRow {
	return RepoRow{
		ID:         info.ID,
		OwnerID:    info.Owner.ID,
		LowerName:  strings.ToLower(info.Repo.GetName()),
		Visibility: vis,
	}
}
