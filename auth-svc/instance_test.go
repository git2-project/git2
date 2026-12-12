package authsvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

type memSettings struct {
	s    *InstanceSettings
	fail error
}

func (m *memSettings) GetInstanceSettings(context.Context) (InstanceSettings, SettingsMeta, error) {
	if m.fail != nil {
		return InstanceSettings{}, SettingsMeta{}, m.fail
	}
	if m.s == nil {
		return InstanceSettings{Name: DefaultInstanceName}, SettingsMeta{}, nil
	}
	return *m.s, SettingsMeta{}, nil
}

func (m *memSettings) PutInstanceSettings(_ context.Context, s InstanceSettings, _ uuid.UUID) (InstanceSettings, SettingsMeta, error) {
	m.s = &s
	return s, SettingsMeta{}, nil
}

// The sign-in pages read the instance name without a session. On a fault
// they get the default, not an error: the sign-in page must still work.
func TestPublicInstance(t *testing.T) {
	read := func(h *Handler) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.Instance(rec, httptest.NewRequest(http.MethodGet, "/api/auth/instance", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		var got PublicInstance
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return got.Name
	}
	settings := &memSettings{}
	h := &Handler{deps: Deps{Settings: settings}}
	if got := read(h); got != "git2" {
		t.Errorf("default = %q", got)
	}
	settings.s = &InstanceSettings{Name: "Acme Git"}
	if got := read(h); got != "Acme Git" {
		t.Errorf("set = %q", got)
	}
	settings.fail = errors.New("connection refused")
	if got := read(h); got != "git2" {
		t.Errorf("on a fault = %q, want the default", got)
	}
	if got := read(&Handler{}); got != "git2" {
		t.Errorf("without a store = %q", got)
	}
}

// The route is public: no token, through the auth router.
func TestPublicInstanceRoute(t *testing.T) {
	h := newHarness(t)
	if rec := h.do(http.MethodGet, "/api/auth/instance", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestCheckInstanceName(t *testing.T) {
	for in, want := range map[string]string{"  Acme Git ": "Acme Git", "Şirket Git": "Şirket Git"} {
		if got, err := CheckInstanceName(in); err != nil || got != want {
			t.Errorf("CheckInstanceName(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "   ", "a\tb", string(make([]rune, 101)), "Acme\u0085Git", "Acme \u202egnirts", "Acme\u200bGit"} {
		if _, err := CheckInstanceName(bad); err == nil {
			t.Errorf("CheckInstanceName(%q) accepted", bad)
		}
	}
}
