// Package health reports whether git2 and the services next to it can reach
// what they depend on (FR-07), for /healthz and the Admin health dashboard
// (FR-69).
//
// The shape is ci-svc's (git2#93): {"status": "ok"|"unhealthy", "checks":
// {"postgres": "up"|"down", ...}, "checked_at": ...}, 200 when every check
// is up and 503 otherwise. Checks run in the background; a request only
// reads the last result, so an unauthenticated /healthz cannot make git2
// ping its database on demand.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/git2-project/git2/internal/httpx"
)

const (
	StatusOK        = "ok"
	StatusUnhealthy = "unhealthy"
	Up              = "up"
	Down            = "down"

	// Interval is how often a Checker runs its probes, as in ci-svc.
	Interval = 10 * time.Second
	// probeTimeout bounds each probe.
	probeTimeout = 3 * time.Second
)

// Probe checks one dependency; nil means up.
type Probe func(ctx context.Context) error

// Report is the last result of a Checker.
type Report struct {
	Status    string            `json:"status"`
	Checks    map[string]string `json:"checks"`
	CheckedAt time.Time         `json:"checked_at"`
}

// Checker runs named probes every Interval and keeps the last result.
type Checker struct {
	probes map[string]Probe
	now    func() time.Time

	mu     sync.RWMutex
	report Report
}

// NewChecker returns a Checker that reports every probe as down until its
// first check.
func NewChecker(probes map[string]Probe) *Checker {
	c := &Checker{probes: probes, now: time.Now}
	checks := make(map[string]string, len(probes))
	for name := range probes {
		checks[name] = Down
	}
	c.report = Report{Status: StatusUnhealthy, Checks: checks}
	return c
}

// Check runs every probe at once and stores the result. A change of a check
// is logged, so the log shows when a dependency went down and came back.
func (c *Checker) Check(ctx context.Context) Report {
	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(c.probes))
	for name, p := range c.probes {
		go func() {
			pctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			results <- result{name, p(pctx)}
		}()
	}
	checks := make(map[string]string, len(c.probes))
	status := StatusOK
	errs := map[string]error{}
	for range c.probes {
		r := <-results
		checks[r.name] = Up
		if r.err != nil {
			checks[r.name] = Down
			status = StatusUnhealthy
			errs[r.name] = r.err
		}
	}
	report := Report{Status: status, Checks: checks, CheckedAt: c.now().UTC()}

	c.mu.Lock()
	prev := c.report
	c.report = report
	c.mu.Unlock()

	for _, name := range sortedKeys(checks) {
		was, is := prev.Checks[name], checks[name]
		switch {
		case is == Down && (was == Up || prev.CheckedAt.IsZero()):
			slog.Warn("health: dependency down", "check", name, "err", errs[name])
		case is == Up && was == Down && !prev.CheckedAt.IsZero():
			slog.Info("health: dependency up again", "check", name)
		}
	}
	return report
}

// Run checks at once, then every Interval until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	c.Check(ctx)
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Check(ctx)
		}
	}
}

// Report returns the last result; the map is a copy.
func (c *Checker) Report() Report {
	c.mu.RLock()
	defer c.mu.RUnlock()
	r := c.report
	r.Checks = make(map[string]string, len(c.report.Checks))
	for k, v := range c.report.Checks {
		r.Checks[k] = v
	}
	return r
}

// Handler serves the last result: 200 when ok, 503 otherwise. It needs no
// sign-in and says nothing beyond up or down: no error text, no host names.
func (c *Checker) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r := c.Report()
		code := http.StatusOK
		if r.Status != StatusOK {
			code = http.StatusServiceUnavailable
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, code, r)
	})
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
