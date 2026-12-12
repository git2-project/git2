package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/health"
)

func TestHealthNeedsAnAdmin(t *testing.T) {
	h := newHarness(t)
	h.health = &health.Board{SelfName: "git2", Self: health.NewChecker(nil)}
	h.setOIDC(h.oidc)
	plain := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	if rec := h.do(http.MethodGet, "/api/admin/health", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a token: status %d, want 401", rec.Code)
	}
	if rec := h.do(http.MethodGet, "/api/admin/health", h.token(plain.ID), nil); rec.Code != http.StatusForbidden {
		t.Errorf("as a user: status %d, want 403", rec.Code)
	}
}

func TestHealthListsEveryService(t *testing.T) {
	h := newHarness(t)
	self := health.NewChecker(map[string]health.Probe{
		"postgres": func(context.Context) error { return nil },
		"redis":    func(context.Context) error { return errors.New("down") },
	})
	self.Check(context.Background())
	ci := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","checks":{"postgres":"up","bucket":"up"},"checked_at":"2026-12-12T10:00:00Z"}`))
	}))
	defer ci.Close()
	h.health = &health.Board{SelfName: "git2", Self: self, Client: ci.Client(), Remotes: []health.Remote{
		{Name: "git-svc"},
		{Name: "ci-svc", URL: ci.URL + "/healthz"},
	}}
	h.setOIDC(h.oidc)

	rec := h.do(http.MethodGet, "/api/admin/health", h.adminToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("Cache-Control is not no-store")
	}
	var got struct {
		Services []struct {
			Name      string            `json:"name"`
			Status    string            `json:"status"`
			Checks    map[string]string `json:"checks"`
			CheckedAt *string           `json:"checked_at"`
		} `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Services) != 3 {
		t.Fatalf("services: %+v", got.Services)
	}
	g, git, ci2 := got.Services[0], got.Services[1], got.Services[2]
	if g.Name != "git2" || g.Status != "unhealthy" || g.Checks["redis"] != "down" || g.Checks["postgres"] != "up" || g.CheckedAt == nil {
		t.Errorf("git2: %+v", g)
	}
	if git.Name != "git-svc" || git.Status != "not_configured" || git.CheckedAt != nil || git.Checks == nil {
		t.Errorf("git-svc: %+v", git)
	}
	if ci2.Name != "ci-svc" || ci2.Status != "ok" || ci2.Checks["bucket"] != "up" || *ci2.CheckedAt != "2026-12-12T10:00:00Z" {
		t.Errorf("ci-svc: %+v", ci2)
	}
}
