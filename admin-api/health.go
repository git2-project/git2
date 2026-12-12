package adminapi

import (
	"net/http"

	"github.com/git2-project/git2/internal/httpx"
)

// GetHealth is the health dashboard (FR-69, UC-24): git2 itself, then each
// service next to it, with the dependencies each one checks (FR-07). It
// always answers 200; a service that cannot be read is listed as down.
func (h *Handler) GetHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"services": h.deps.Health.Services(r.Context())})
}
