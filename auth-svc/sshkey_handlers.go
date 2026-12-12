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

type AddSSHKeyRequest struct {
	Title string `json:"title,omitempty"`
	Key   string `json:"key"`
}

// SSHKeyResponse is the wire shape of a key. The public key is public, so
// it is returned.
type SSHKeyResponse struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	KeyType     string     `json:"key_type"`
	PublicKey   string     `json:"public_key"`
	Fingerprint string     `json:"fingerprint"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

func toSSHKeyResponse(k SSHKey) SSHKeyResponse {
	return SSHKeyResponse{
		ID: k.ID, Title: k.Title, KeyType: k.KeyType, PublicKey: k.PublicKey,
		Fingerprint: k.Fingerprint, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt,
	}
}

type SSHKeyListResponse struct {
	Keys []SSHKeyResponse `json:"keys"`
}

// ListSSHKeys answers GET /api/auth/ssh-keys: the caller's keys, newest first.
func (h *Handler) ListSSHKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := h.deps.SSHKeys.ListSSHKeys(r.Context(), UserID(r.Context()))
	if err != nil {
		slog.Error("list SSH keys", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not list keys, try again")
		return
	}
	out := SSHKeyListResponse{Keys: make([]SSHKeyResponse, len(keys))}
	for i, k := range keys {
		out.Keys[i] = toSSHKeyResponse(k)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// AddSSHKey answers POST /api/auth/ssh-keys (FR-19).
func (h *Handler) AddSSHKey(w http.ResponseWriter, r *http.Request) {
	var req AddSSHKeyRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	parsed, err := parseSSHKey(req.Key)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	title, err := sshKeyTitle(req.Title, parsed)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := h.deps.SSHKeys.CreateSSHKey(r.Context(), SSHKey{
		UserID:      UserID(r.Context()),
		Title:       title,
		KeyType:     parsed.keyType,
		PublicKey:   parsed.publicKey,
		Fingerprint: parsed.fingerprint,
	})
	switch {
	case errors.Is(err, ErrSSHKeyTaken):
		httpx.Error(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		slog.Error("add SSH key", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not add key, try again")
		return
	}
	httpx.JSON(w, http.StatusCreated, toSSHKeyResponse(created))
}

// DeleteSSHKey answers DELETE /api/auth/ssh-keys/{key_id}. Another user's
// key is a 404, like a missing one.
func (h *Handler) DeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "key_id"))
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "key not found")
		return
	}
	err = h.deps.SSHKeys.DeleteSSHKey(r.Context(), UserID(r.Context()), id)
	switch {
	case errors.Is(err, ErrSSHKeyNotFound):
		httpx.Error(w, http.StatusNotFound, "key not found")
		return
	case err != nil:
		slog.Error("delete SSH key", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not delete key, try again")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
