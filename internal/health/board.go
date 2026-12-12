package health

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// Service states on the dashboard. A service is down when its /healthz
// could not be read, and not_configured when git2 has no address for it.
const (
	ServiceOK            = "ok"
	ServiceUnhealthy     = "unhealthy"
	ServiceDown          = "down"
	ServiceNotConfigured = "not_configured"

	// FetchTimeout bounds the read of another service's /healthz (git2#93).
	FetchTimeout = 3 * time.Second

	maxBody   = 64 << 10
	maxChecks = 20
)

// Service is one row of the dashboard.
type Service struct {
	Name   string            `json:"name"`
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
	// CheckedAt is when the service last checked its dependencies, as it
	// says, or else when git2 tried to read it. Zero when not configured.
	CheckedAt *time.Time `json:"checked_at"`
}

// Remote is another service with a /healthz in git2's shape. An empty URL
// means git2 has no address for it.
type Remote struct {
	Name string
	URL  string
}

// Board puts git2's own report and the other services together.
type Board struct {
	SelfName string
	Self     *Checker
	Remotes  []Remote
	Client   *http.Client
}

// Services returns git2 first, then the remotes in order, read at once.
func (b *Board) Services(ctx context.Context) []Service {
	out := make([]Service, 1+len(b.Remotes))
	r := b.Self.Report()
	out[0] = Service{Name: b.SelfName, Status: r.Status, Checks: r.Checks}
	if !r.CheckedAt.IsZero() {
		out[0].CheckedAt = &r.CheckedAt
	}
	client := b.Client
	if client == nil {
		client = &http.Client{}
	}
	var wg sync.WaitGroup
	for i, rm := range b.Remotes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[1+i] = Fetch(ctx, client, rm)
		}()
	}
	wg.Wait()
	return out
}

var checkName = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

// Fetch reads one service's /healthz. 200 is ok and 503 unhealthy, with
// the checks the body lists; anything else, a timeout or a refused
// connection is down. Only check names of a sane shape with up or down are
// kept: the dashboard shows what another process wrote.
func Fetch(ctx context.Context, client *http.Client, rm Remote) Service {
	s := Service{Name: rm.Name, Status: ServiceNotConfigured, Checks: map[string]string{}}
	if rm.URL == "" {
		return s
	}
	tried := time.Now().UTC()
	s.CheckedAt = &tried
	s.Status = ServiceDown

	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rm.URL, nil)
	if err != nil {
		return s
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return s
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		s.Status = ServiceOK
	case http.StatusServiceUnavailable:
		s.Status = ServiceUnhealthy
	default:
		return s
	}

	var body struct {
		Status    string            `json:"status"`
		Checks    map[string]string `json:"checks"`
		CheckedAt time.Time         `json:"checked_at"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		// A plain 200 (an older service) is ok without checks.
		return s
	}
	for name, v := range body.Checks {
		if len(s.Checks) == maxChecks {
			break
		}
		if checkName.MatchString(name) && (v == Up || v == Down) {
			s.Checks[name] = v
			if v == Down {
				s.Status = ServiceUnhealthy
			}
		}
	}
	if body.Status != "" && body.Status != StatusOK {
		s.Status = ServiceUnhealthy
	}
	if !body.CheckedAt.IsZero() {
		at := body.CheckedAt.UTC()
		s.CheckedAt = &at
	}
	return s
}
