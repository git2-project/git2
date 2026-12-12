package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func probe(up *atomic.Bool) Probe {
	return func(context.Context) error {
		if up.Load() {
			return nil
		}
		return errors.New("connection refused")
	}
}

func TestCheckerReportsEachDependency(t *testing.T) {
	var pg, rd atomic.Bool
	pg.Store(true)
	rd.Store(true)
	c := NewChecker(map[string]Probe{"postgres": probe(&pg), "redis": probe(&rd)})

	// Before the first check nothing is known to be up.
	if r := c.Report(); r.Status != StatusUnhealthy || r.Checks["postgres"] != Down {
		t.Fatalf("before a check: %+v", r)
	}

	c.Check(context.Background())
	if r := c.Report(); r.Status != StatusOK || r.Checks["postgres"] != Up || r.Checks["redis"] != Up || r.CheckedAt.IsZero() {
		t.Fatalf("all up: %+v", r)
	}

	rd.Store(false)
	c.Check(context.Background())
	r := c.Report()
	if r.Status != StatusUnhealthy || r.Checks["postgres"] != Up || r.Checks["redis"] != Down {
		t.Fatalf("redis down: %+v", r)
	}
	// Report hands out a copy.
	r.Checks["redis"] = Up
	if c.Report().Checks["redis"] != Down {
		t.Fatal("Report shares its map")
	}
}

func TestCheckerBoundsASlowProbe(t *testing.T) {
	c := NewChecker(map[string]Probe{"postgres": func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if r := c.Check(ctx); r.Checks["postgres"] != Down {
		t.Fatalf("a probe that never answers: %+v", r)
	}
}

func TestHandlerServesTheLastResultOnly(t *testing.T) {
	var pg atomic.Bool
	pg.Store(true)
	calls := atomic.Int32{}
	c := NewChecker(map[string]Probe{"postgres": func(ctx context.Context) error {
		calls.Add(1)
		return probe(&pg)(ctx)
	}})
	c.Check(context.Background())

	get := func() (int, Report) {
		rec := httptest.NewRecorder()
		c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		var r Report
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Error("Cache-Control is not no-store")
		}
		return rec.Code, r
	}
	if code, r := get(); code != http.StatusOK || r.Status != StatusOK || r.Checks["postgres"] != Up {
		t.Fatalf("up: %d %+v", code, r)
	}
	pg.Store(false)
	if code, _ := get(); code != http.StatusOK {
		t.Fatalf("a request ran a check: status %d", code)
	}
	c.Check(context.Background())
	if code, r := get(); code != http.StatusServiceUnavailable || r.Status != StatusUnhealthy {
		t.Fatalf("down: %d %+v", code, r)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("probe ran %d times, want 2 (requests must not run it)", n)
	}
}

func TestFetch(t *testing.T) {
	at := "2026-12-08T11:43:43Z"
	cases := []struct {
		name       string
		code       int
		body       string
		wantStatus string
		wantChecks map[string]string
		wantAt     bool
	}{
		{"ok", 200, `{"status":"ok","checks":{"postgres":"up","bucket":"up"},"checked_at":"` + at + `"}`, ServiceOK, map[string]string{"postgres": Up, "bucket": Up}, true},
		{"unhealthy", 503, `{"status":"unhealthy","checks":{"postgres":"up","redis":"down"},"checked_at":"` + at + `"}`, ServiceUnhealthy, map[string]string{"postgres": Up, "redis": Down}, true},
		{"a down check on a 200", 200, `{"status":"ok","checks":{"redis":"down"}}`, ServiceUnhealthy, map[string]string{"redis": Down}, false},
		{"plain 200", 200, `ok`, ServiceOK, map[string]string{}, false},
		{"plain 503", 503, ``, ServiceUnhealthy, map[string]string{}, false},
		{"other status", 500, `{"status":"ok"}`, ServiceDown, map[string]string{}, false},
		{"odd checks dropped", 200, `{"status":"ok","checks":{"Postgres <b>":"up","redis":"maybe","pg":"up"}}`, ServiceOK, map[string]string{"pg": Up}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			s := Fetch(context.Background(), srv.Client(), Remote{Name: "ci-svc", URL: srv.URL + "/healthz"})
			if s.Name != "ci-svc" || s.Status != tc.wantStatus {
				t.Fatalf("got %+v, want status %s", s, tc.wantStatus)
			}
			if len(s.Checks) != len(tc.wantChecks) {
				t.Fatalf("checks %v, want %v", s.Checks, tc.wantChecks)
			}
			for k, v := range tc.wantChecks {
				if s.Checks[k] != v {
					t.Fatalf("checks %v, want %v", s.Checks, tc.wantChecks)
				}
			}
			if s.CheckedAt == nil {
				t.Fatal("no checked_at")
			}
			if tc.wantAt && s.CheckedAt.Format(time.RFC3339) != at {
				t.Fatalf("checked_at %v, want the service's %s", s.CheckedAt, at)
			}
		})
	}
}

func TestFetchDownAndNotConfigured(t *testing.T) {
	if s := Fetch(context.Background(), http.DefaultClient, Remote{Name: "ci-svc"}); s.Status != ServiceNotConfigured || s.CheckedAt != nil {
		t.Fatalf("no URL: %+v", s)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	addr := srv.URL
	srv.Close()
	if s := Fetch(context.Background(), http.DefaultClient, Remote{Name: "git-svc", URL: addr + "/healthz"}); s.Status != ServiceDown {
		t.Fatalf("refused: %+v", s)
	}

	stall := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stall }))
	defer slow.Close()
	defer close(stall)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if s := Fetch(ctx, slow.Client(), Remote{Name: "git-svc", URL: slow.URL}); s.Status != ServiceDown {
		t.Fatalf("timed out: %+v", s)
	}
}

func TestBoardPutsGit2First(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	self := NewChecker(map[string]Probe{"postgres": probe(&up), "redis": probe(&up)})
	self.Check(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unhealthy","checks":{"bucket":"down"}}`))
	}))
	defer srv.Close()

	b := &Board{SelfName: "git2", Self: self, Client: srv.Client(), Remotes: []Remote{
		{Name: "git-svc", URL: srv.URL + "/healthz"},
		{Name: "ci-svc"},
	}}
	got := b.Services(context.Background())
	want := []struct{ name, status string }{{"git2", ServiceOK}, {"git-svc", ServiceUnhealthy}, {"ci-svc", ServiceNotConfigured}}
	if len(got) != len(want) {
		t.Fatalf("got %d services", len(got))
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Status != w.status {
			t.Errorf("service %d: %s %s, want %s %s", i, got[i].Name, got[i].Status, w.name, w.status)
		}
	}
	if got[0].Checks["postgres"] != Up || got[0].CheckedAt == nil {
		t.Errorf("git2: %+v", got[0])
	}
}
