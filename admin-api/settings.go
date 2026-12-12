package adminapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
)

// Instance settings (FR-65, docs/design/instance-settings-v0.md). Admin
// edits them here; what only the operator may change is shown read-only.

// Settings is the contract's InstanceSettingsView.
type Settings struct {
	Instance InstanceSection `json:"instance"`
	// ExternalURL is GIT2_EXTERNAL_URL: read-only here, since the gateway
	// and clone URLs use it too, and a change needs a restart.
	ExternalURL string `json:"external_url"`
}

type InstanceSection struct {
	Name string `json:"name"`
	// UpdatedAt and UpdatedBy are null until an admin first changes the
	// section.
	UpdatedAt *time.Time `json:"updated_at"`
	UpdatedBy *string    `json:"updated_by"`
}

type UpdateInstanceSettingsRequest struct {
	Name *string `json:"name"`
}

func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	s, meta, err := h.deps.Settings.GetInstanceSettings(r.Context())
	if err != nil {
		slog.Error("admin: get instance settings", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not read the settings, try again")
		return
	}
	httpx.JSON(w, http.StatusOK, h.settingsView(r, s, meta))
}

// UpdateInstanceSettings answers PATCH /admin/settings/instance. A change is
// audited with its old and new value (UC-31 A1).
func (h *Handler) UpdateInstanceSettings(w http.ResponseWriter, r *http.Request) {
	var req UpdateInstanceSettingsRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == nil {
		httpx.Error(w, http.StatusBadRequest, "nothing to update")
		return
	}
	name, err := authsvc.CheckInstanceName(*req.Name)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	before, meta, err := h.deps.Settings.GetInstanceSettings(r.Context())
	if err != nil {
		slog.Error("admin: get instance settings", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not read the settings, try again")
		return
	}
	if name == before.Name {
		httpx.JSON(w, http.StatusOK, h.settingsView(r, before, meta))
		return
	}
	after := before
	after.Name = name
	saved, meta, err := h.deps.Settings.PutInstanceSettings(r.Context(), after, authsvc.UserID(r.Context()))
	if err != nil {
		slog.Error("admin: put instance settings", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not save the settings, try again")
		return
	}
	h.audit(r, authsvc.AuditEntry{
		Action: "settings.instance_update", ObjectType: "settings", ObjectID: "instance", ObjectName: "instance",
		Details: map[string]any{"name": fromTo(before.Name, saved.Name)},
	})
	httpx.JSON(w, http.StatusOK, h.settingsView(r, saved, meta))
}

func (h *Handler) settingsView(r *http.Request, s authsvc.InstanceSettings, meta authsvc.SettingsMeta) Settings {
	v := Settings{Instance: InstanceSection{Name: s.Name}, ExternalURL: h.deps.ExternalURL}
	if !meta.UpdatedAt.IsZero() {
		at := meta.UpdatedAt
		v.Instance.UpdatedAt = &at
	}
	if meta.UpdatedBy != uuid.Nil {
		// Who changed it, by name; an account that cannot be read now
		// shows as its id.
		name := meta.UpdatedBy.String()
		if u, err := h.deps.Users.FindByID(r.Context(), meta.UpdatedBy); err == nil {
			name = u.Username
		} else if !errors.Is(err, authsvc.ErrNotFound) {
			slog.Warn("admin: find who changed the settings", "err", err)
		}
		v.Instance.UpdatedBy = &name
	}
	return v
}
