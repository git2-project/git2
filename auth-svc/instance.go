package authsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Instance settings (FR-65, docs/design/instance-settings-v0.md): what an
// admin edits in Admin, kept per section in auth_svc.instance_settings
// (016_auth_instance_settings.sql). admin-api reads and writes them through
// the store methods here, like users and teams. Settings only the operator
// may change (GIT2_EXTERNAL_URL, the backup destination and key) are not
// here: they are in git2.yaml and the environment.

// DefaultInstanceName is the name until an admin sets one.
const DefaultInstanceName = "git2"

const maxInstanceNameLen = 100

// InstanceSettings is the "instance" section.
type InstanceSettings struct {
	// Name is how the instance calls itself: on the sign-in pages and in
	// the top bar, for example "Acme Git".
	Name string `json:"name"`
}

// SettingsMeta says when a section last changed and who changed it. A
// section that never changed has the zero value.
type SettingsMeta struct {
	UpdatedAt time.Time
	UpdatedBy uuid.UUID
}

// SettingsStore reads and writes the sections. PostgresStore implements it.
type SettingsStore interface {
	GetInstanceSettings(ctx context.Context) (InstanceSettings, SettingsMeta, error)
	PutInstanceSettings(ctx context.Context, s InstanceSettings, by uuid.UUID) (InstanceSettings, SettingsMeta, error)
}

// CheckInstanceName trims the name and checks it: 1-100 characters, no
// control characters (C0, DEL and C1) and no format characters (Cf: bidi
// overrides such as U+202E, zero-width ones), which could make the sign-in
// page show a misleading name (#102 review).
func CheckInstanceName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxInstanceNameLen {
		return "", &InputError{msg: fmt.Sprintf("name must be 1-%d characters", maxInstanceNameLen)}
	}
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return "", &InputError{msg: "name must not contain control characters"}
	}
	return s, nil
}

func (s *PostgresStore) GetInstanceSettings(ctx context.Context) (InstanceSettings, SettingsMeta, error) {
	out := InstanceSettings{Name: DefaultInstanceName}
	var raw []byte
	var meta SettingsMeta
	var by *uuid.UUID
	err := s.db.QueryRow(ctx, `SELECT value, updated_at, updated_by FROM auth_svc.instance_settings WHERE section = 'instance'`).
		Scan(&raw, &meta.UpdatedAt, &by)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, SettingsMeta{}, nil
	case err != nil:
		return InstanceSettings{}, SettingsMeta{}, fmt.Errorf("get instance settings: %w", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return InstanceSettings{}, SettingsMeta{}, fmt.Errorf("instance settings: %w", err)
	}
	if out.Name == "" {
		out.Name = DefaultInstanceName
	}
	if by != nil {
		meta.UpdatedBy = *by
	}
	return out, meta, nil
}

func (s *PostgresStore) PutInstanceSettings(ctx context.Context, in InstanceSettings, by uuid.UUID) (InstanceSettings, SettingsMeta, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return InstanceSettings{}, SettingsMeta{}, err
	}
	var byArg *uuid.UUID
	if by != uuid.Nil {
		byArg = &by
	}
	var meta SettingsMeta
	if err := s.db.QueryRow(ctx, `
		INSERT INTO auth_svc.instance_settings (section, value, updated_by) VALUES ('instance', $1, $2)
		ON CONFLICT (section) DO UPDATE SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by
		RETURNING updated_at`, raw, byArg).Scan(&meta.UpdatedAt); err != nil {
		return InstanceSettings{}, SettingsMeta{}, fmt.Errorf("put instance settings: %w", err)
	}
	meta.UpdatedBy = by
	return in, meta, nil
}

// PublicInstance is what anyone may read, before signing in: the sign-in
// pages show the instance's name.
type PublicInstance struct {
	Name string `json:"name"`
}

// Instance answers GET /api/auth/instance. Without a settings store, or on
// a database fault, it answers the default name rather than an error: the
// sign-in page must work either way.
func (h *Handler) Instance(w http.ResponseWriter, r *http.Request) {
	name := DefaultInstanceName
	if h.deps.Settings != nil {
		s, _, err := h.deps.Settings.GetInstanceSettings(r.Context())
		if err != nil {
			slog.Warn("instance: read settings; answering the default name", "err", err)
		} else {
			name = s.Name
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	httpx.JSON(w, http.StatusOK, PublicInstance{Name: name})
}
