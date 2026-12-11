package authsvc

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// headerPAT carries a new token's value, once: tokens never travel in a
// response body (NFR-03).
const headerPAT = "X-Personal-Access-Token"

type CreatePATRequest struct {
	Name      string     `json:"name"`
	Scopes    []Scope    `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// PATResponse is the wire shape of a token. The value is never in it.
type PATResponse struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Scopes      []Scope    `json:"scopes"`
	TokenPrefix string     `json:"token_prefix"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
}

func toPATResponse(p PAT) PATResponse {
	return PATResponse{
		ID: p.ID, Name: p.Name, Scopes: p.Scopes, TokenPrefix: p.Prefix,
		CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt, ExpiresAt: p.ExpiresAt,
	}
}

type PATListResponse struct {
	Tokens []PATResponse `json:"tokens"`
}

// ListPATs answers GET /api/auth/tokens: the caller's tokens, newest first.
func (h *Handler) ListPATs(w http.ResponseWriter, r *http.Request) {
	pats, err := h.deps.PATs.ListPATs(r.Context(), UserID(r.Context()))
	if err != nil {
		slog.Error("list personal access tokens", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not list tokens, try again")
		return
	}
	out := PATListResponse{Tokens: make([]PATResponse, len(pats))}
	for i, p := range pats {
		out.Tokens[i] = toPATResponse(p)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// CreatePAT answers POST /api/auth/tokens. The value is in the
// X-Personal-Access-Token header of this answer and nowhere else, ever.
func (h *Handler) CreatePAT(w http.ResponseWriter, r *http.Request) {
	var req CreatePATRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name, err := normalizePATName(req.Name)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	scopes, err := normalizeScopes(req.Scopes)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ExpiresAt != nil && !req.ExpiresAt.After(time.Now()) {
		httpx.Error(w, http.StatusBadRequest, "expires_at must be in the future")
		return
	}

	token, err := generatePAT()
	if err != nil {
		slog.Error("create personal access token", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not create token")
		return
	}
	created, err := h.deps.PATs.CreatePAT(r.Context(), NewPAT{
		UserID:    UserID(r.Context()),
		Name:      name,
		Hash:      HashPAT(token),
		Prefix:    token[:patShownLen],
		Scopes:    scopes,
		ExpiresAt: req.ExpiresAt,
	})
	switch {
	case errors.Is(err, ErrPATNameTaken), errors.Is(err, ErrPATLimit):
		httpx.Error(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		slog.Error("create personal access token", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not create token, try again")
		return
	}
	w.Header().Set(headerPAT, token)
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, toPATResponse(created))
}

// DeletePAT answers DELETE /api/auth/tokens/{token_id}. Another user's token
// is a 404, like a missing one.
func (h *Handler) DeletePAT(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "token_id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "token not found")
		return
	}
	err = h.deps.PATs.DeletePAT(r.Context(), UserID(r.Context()), id)
	switch {
	case errors.Is(err, ErrPATNotFound):
		httpx.Error(w, http.StatusNotFound, "token not found")
		return
	case err != nil:
		slog.Error("delete personal access token", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not revoke token, try again")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
