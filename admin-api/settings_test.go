package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
)

func (s *memStore) GetInstanceSettings(context.Context) (authsvc.InstanceSettings, authsvc.SettingsMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamFail != nil {
		return authsvc.InstanceSettings{}, authsvc.SettingsMeta{}, s.teamFail
	}
	if s.instance == nil {
		return authsvc.InstanceSettings{Name: authsvc.DefaultInstanceName}, authsvc.SettingsMeta{}, nil
	}
	return *s.instance, s.instanceMeta, nil
}

func (s *memStore) PutInstanceSettings(_ context.Context, in authsvc.InstanceSettings, by uuid.UUID) (authsvc.InstanceSettings, authsvc.SettingsMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamFail != nil {
		return authsvc.InstanceSettings{}, authsvc.SettingsMeta{}, s.teamFail
	}
	s.instance = &in
	s.instanceMeta = authsvc.SettingsMeta{UpdatedAt: time.Now(), UpdatedBy: by}
	return in, s.instanceMeta, nil
}

// FR-65: the instance name, edited in Admin, audited with its old and new
// value (UC-31 A1); the external URL is shown read-only.
func TestInstanceSettings(t *testing.T) {
	h := newHarness(t)
	rec := h.do(http.MethodGet, "/api/admin/settings", h.adminToken, nil)
	got := decode[Settings](t, rec)
	if rec.Code != http.StatusOK || got.Instance.Name != "git2" || got.Instance.UpdatedAt != nil || got.Instance.UpdatedBy != nil ||
		got.ExternalURL != "https://git.example.test" {
		t.Fatalf("defaults: %d %+v", rec.Code, got)
	}

	rec = h.do(http.MethodPatch, "/api/admin/settings/instance", h.adminToken, map[string]any{"name": "  Acme Git  "})
	got = decode[Settings](t, rec)
	if rec.Code != http.StatusOK || got.Instance.Name != "Acme Git" || got.Instance.UpdatedAt == nil ||
		got.Instance.UpdatedBy == nil || *got.Instance.UpdatedBy != "root" {
		t.Fatalf("update: %d %+v", rec.Code, got)
	}
	e := h.lastAudit()
	name, _ := e.Details["name"].(map[string]any)
	if e.Action != "settings.instance_update" || e.ActorUsername != "root" || name["from"] != "git2" || name["to"] != "Acme Git" {
		t.Fatalf("audit = %+v", e)
	}

	// The same name again is not a change: nothing is written or audited.
	n := len(h.actions())
	if rec := h.do(http.MethodPatch, "/api/admin/settings/instance", h.adminToken, map[string]any{"name": "Acme Git"}); rec.Code != http.StatusOK {
		t.Fatalf("same name: %d", rec.Code)
	}
	if len(h.actions()) != n {
		t.Fatal("an unchanged name was audited")
	}

	for name, body := range map[string]any{
		"empty":         map[string]any{"name": "   "},
		"too long":      map[string]any{"name": strings.Repeat("a", 101)},
		"control":       map[string]any{"name": "Acme\nGit"},
		"nothing":       map[string]any{},
		"unknown field": `{"name":"x","external_url":"https://evil.example"}`,
	} {
		if rec := h.do(http.MethodPatch, "/api/admin/settings/instance", h.adminToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, rec.Code)
		}
	}
	if len(h.actions()) != n || h.store.instance.Name != "Acme Git" {
		t.Fatal("a refused update changed something")
	}
}

func TestInstanceSettingsAreForAdmins(t *testing.T) {
	h := newHarness(t)
	user := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	tok := h.token(user.ID)
	if rec := h.do(http.MethodGet, "/api/admin/settings", tok, nil); rec.Code != http.StatusForbidden {
		t.Errorf("get as a user: %d", rec.Code)
	}
	if rec := h.do(http.MethodPatch, "/api/admin/settings/instance", tok, map[string]any{"name": "Mine"}); rec.Code != http.StatusForbidden {
		t.Errorf("update as a user: %d", rec.Code)
	}
	if rec := h.do(http.MethodPatch, "/api/admin/settings/instance", "", map[string]any{"name": "Mine"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("update without a token: %d", rec.Code)
	}
}

// A database fault is a 503, never a 401.
func TestInstanceSettingsDatabaseFault(t *testing.T) {
	h := newHarness(t)
	h.store.mu.Lock()
	h.store.teamFail = errors.New("connection refused")
	h.store.mu.Unlock()
	if rec := h.do(http.MethodGet, "/api/admin/settings", h.adminToken, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("get: %d", rec.Code)
	}
	if rec := h.do(http.MethodPatch, "/api/admin/settings/instance", h.adminToken, map[string]any{"name": "Acme"}); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("update: %d", rec.Code)
	}
}
