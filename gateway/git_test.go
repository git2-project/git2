package gateway

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// gitPassword is deniz's read-write token, gitReadToken a read-only one. The
// fake does not check the token's shape; authsvc.Credentials does.
const (
	gitPassword  = "right-token"
	gitReadToken = "read-only-token"
)

// fakeCreds knows one active user, "deniz".
type fakeCreds struct {
	user  authsvc.User
	fault error
	calls atomic.Int32
}

func (c *fakeCreds) Check(_ context.Context, username, token string) (authsvc.User, []authsvc.Scope, error) {
	c.calls.Add(1)
	if c.fault != nil {
		return authsvc.User{}, nil, c.fault
	}
	if !strings.EqualFold(username, c.user.Username) {
		return authsvc.User{}, nil, authsvc.ErrBadCredentials
	}
	switch token {
	case gitPassword:
		return c.user, []authsvc.Scope{authsvc.ScopeRead, authsvc.ScopeWrite}, nil
	case gitReadToken:
		return c.user, []authsvc.Scope{authsvc.ScopeRead}, nil
	}
	return authsvc.User{}, nil, authsvc.ErrBadCredentials
}

// fakeRepos knows deniz's repository "api".
type fakeRepos struct {
	owner, id uuid.UUID
	fault     error
}

func (r *fakeRepos) Find(_ context.Context, ownerID uuid.UUID, name string) (uuid.UUID, error) {
	if r.fault != nil {
		return uuid.Nil, r.fault
	}
	if ownerID == r.owner && strings.EqualFold(name, "api") {
		return r.id, nil
	}
	return uuid.Nil, errRepoNotFound
}

type gitFixture struct {
	*fixture
	creds  *fakeCreds
	repos  *fakeRepos
	gitSvc *upstream
}

func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	user := authsvc.User{ID: uuid.New(), Username: "deniz", IsActive: true}
	g := &gitFixture{
		creds:  &fakeCreds{user: user},
		repos:  &fakeRepos{owner: user.ID, id: uuid.New()},
		gitSvc: newUpstream(t),
	}
	svc, _ := url.Parse(g.gitSvc.srv.URL)
	ext, _ := url.Parse("https://git.example.com")
	g.fixture = newFixture(t, func(d *Deps) {
		d.Git = &GitDeps{Creds: g.creds, Repos: g.repos, Limiter: NewSignInLimiter(d.Redis), GitSvc: svc, ExternalURL: ext}
	})
	return g
}

func basic(user, pass string) map[string]string {
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth(user, pass)
	return map[string]string{"Authorization": req.Header.Get("Authorization")}
}

const refsPath = "/deniz/api.git/info/refs?service=git-upload-pack"

func TestGitSignInIsRequired(t *testing.T) {
	g := newGitFixture(t)
	cases := map[string]map[string]string{
		"no credentials": nil,
		"wrong password": basic("deniz", "wrong"),
		"unknown user":   basic("nobody", gitPassword),
		"bearer token":   {"Authorization": "Bearer something"},
	}
	for name, hdr := range cases {
		t.Run(name, func(t *testing.T) {
			rec := g.do(t, http.MethodGet, refsPath, hdr)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != gitChallenge {
				t.Fatalf("WWW-Authenticate = %q, want %q so git asks for credentials", got, gitChallenge)
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
				t.Fatalf("Content-Type = %q, want plain text for the git client", rec.Header().Get("Content-Type"))
			}
		})
	}
	if n := len(g.gitSvc.calls()); n != 0 {
		t.Fatalf("git-svc got %d requests without a signed-in user", n)
	}
}

func TestGitForwardsByIDWithTheUserAndWithoutThePassword(t *testing.T) {
	g := newGitFixture(t)
	hdr := basic("Deniz", gitPassword)
	hdr[headerUserID] = uuid.NewString() // a client claiming another user
	hdr[headerRepoRole] = "maintain"     // a client claiming a higher role
	hdr["X-Real-IP"] = "10.0.0.1"

	rec := g.do(t, http.MethodGet, "/Deniz/API.git/info/refs?service=git-upload-pack", hdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body)
	}
	calls := g.gitSvc.calls()
	if len(calls) != 1 {
		t.Fatalf("git-svc got %d requests, want 1", len(calls))
	}
	got := calls[0]
	if want := "/" + g.repos.id.String() + ".git/info/refs"; got.URL.Path != want {
		t.Errorf("path = %q, want %q", got.URL.Path, want)
	}
	if got.URL.RawQuery != "service=git-upload-pack" {
		t.Errorf("query = %q, want the service kept", got.URL.RawQuery)
	}
	if got.Header.Get(headerUserID) != g.creds.user.ID.String() {
		t.Errorf("%s = %q, want the signed-in user %s", headerUserID, got.Header.Get(headerUserID), g.creds.user.ID)
	}
	if got.Header.Get(headerRepoRole) != "write" {
		t.Errorf("%s = %q, want write: the owner capped by a write token", headerRepoRole, got.Header.Get(headerRepoRole))
	}
	if got.Header.Get("Authorization") != "" {
		t.Error("the client's password reached git-svc")
	}
	if got.Header.Get("X-Real-IP") != "203.0.113.7" {
		t.Errorf("X-Real-IP = %q, want the connection's address", got.Header.Get("X-Real-IP"))
	}
	if len(g.up.calls()) != 0 {
		t.Error("a Git request reached git2 core")
	}
}

func TestGitOnlyTheOwnerReachesARepository(t *testing.T) {
	g := newGitFixture(t)
	for _, p := range []string{
		"/murat/api.git/info/refs?service=git-upload-pack", // someone else's
		"/deniz/missing.git/info/refs?service=git-upload-pack",
	} {
		if rec := g.do(t, http.MethodGet, p, basic("deniz", gitPassword)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
	if n := len(g.gitSvc.calls()); n != 0 {
		t.Fatalf("git-svc got %d requests for repositories the user may not use", n)
	}
}

func TestGitServesOnlySmartHTTPPaths(t *testing.T) {
	g := newGitFixture(t)
	for _, p := range []string{"/deniz/api.git/config", "/deniz/api.git/objects/info/packs", "/deniz/api.git/HEAD", "/deniz/api.git/info/lfs/locks"} {
		if rec := g.do(t, http.MethodGet, p, basic("deniz", gitPassword)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
	if n := g.creds.calls.Load(); n != 0 {
		t.Errorf("credentials checked %d times for paths that are never served", n)
	}
}

func TestGitPathsDoNotCatchOtherRoutes(t *testing.T) {
	g := newGitFixture(t)
	// A Dash page and an API path whose second segment is not "<name>.git".
	if rec := g.do(t, http.MethodGet, "/deniz/api", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "DASH INDEX") {
		t.Errorf("/deniz/api: status %d body %q, want the Dash app", rec.Code, rec.Body)
	}
	if rec := g.do(t, http.MethodGet, "/deniz/.git/info/refs", nil); strings.Contains(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Error("/deniz/.git (empty repository name) was treated as a Git route")
	}
}

func TestGitFaultsAre503NotSignOut(t *testing.T) {
	t.Run("user store down", func(t *testing.T) {
		g := newGitFixture(t)
		g.creds.fault = errors.New("connection refused")
		if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword)); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
	})
	t.Run("git-svc lookup down", func(t *testing.T) {
		g := newGitFixture(t)
		g.repos.fault = errors.New("unavailable")
		if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword)); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
	})
	t.Run("git-svc Smart HTTP down", func(t *testing.T) {
		g := newGitFixture(t)
		g.gitSvc.srv.Close()
		if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword)); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
	})
}

func TestGitFailedSignInsAreLimited(t *testing.T) {
	g := newGitFixture(t)
	for i := 0; i < signInFailsPerIP; i++ {
		if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", "wrong")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: status %d, want 401", i+1, rec.Code)
		}
	}
	checks := g.creds.calls.Load()
	rec := g.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after %d failures: status %d Retry-After %q, want 429 with Retry-After",
			signInFailsPerIP, rec.Code, rec.Header().Get("Retry-After"))
	}
	if g.creds.calls.Load() != checks {
		t.Error("the password was still checked while blocked; a blocked guesser must not cost bcrypt time")
	}

	// A correct sign-in from the same IP does not count, and requests
	// without credentials (git's first try) never do.
	g2 := newGitFixture(t)
	for i := 0; i < signInFailsPerIP+5; i++ {
		g2.do(t, http.MethodGet, refsPath, nil)
		g2.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword))
	}
	if rec := g2.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword)); rec.Code != http.StatusOK {
		t.Fatalf("successful sign-ins were limited: status %d", rec.Code)
	}
}

func TestGitSignInLimitFailsOpenWhenRedisIsDown(t *testing.T) {
	g := newGitFixture(t)
	g.mr.Close()
	if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", gitPassword)); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: the password check stays the boundary", rec.Code)
	}
	if rec := g.do(t, http.MethodGet, refsPath, basic("deniz", "wrong")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password with Redis down: status %d, want 401", rec.Code)
	}
}

// A clone must stream: the client sees git-svc's first bytes before git-svc
// has finished, not after the whole pack is buffered in the gateway.
func TestGitResponsesStream(t *testing.T) {
	release := make(chan struct{})
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A known length: Go's proxy streams chunked responses on its own,
		// but buffers these unless told to flush every write.
		w.Header().Set("Content-Length", "11")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "rest\n")
	}))
	defer svc.Close()
	defer close(release)

	g := newGitFixture(t)
	target, _ := url.Parse(svc.URL)
	rdb := redis.NewClient(&redis.Options{Addr: g.mr.Addr()})
	defer rdb.Close()
	h, err := New(Deps{JWT: g.jwt, Redis: rdb, Core: target, WebDir: webDir(t),
		Git: &GitDeps{Creds: g.creds, Repos: g.repos, Limiter: NewSignInLimiter(rdb), GitSvc: target}})
	must(t, err)
	gw := httptest.NewServer(h)
	defer gw.Close()

	req, _ := http.NewRequest(http.MethodPost, gw.URL+"/deniz/api.git/git-upload-pack", strings.NewReader("0000"))
	req.SetBasicAuth("deniz", gitPassword)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer resp.Body.Close()

	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(resp.Body).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if got != "first\n" {
			t.Fatalf("first line = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the first bytes did not arrive while git-svc was still sending: the gateway buffers")
	}
}

func TestReadyzChecksEveryUpstream(t *testing.T) {
	g := newGitFixture(t)
	if rec := g.do(t, http.MethodGet, "/readyz", nil); rec.Code != http.StatusOK {
		t.Fatalf("all up: status %d, want 200", rec.Code)
	}
	g.gitSvc.srv.Close()
	rec := g.do(t, http.MethodGet, "/readyz", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "git-svc") {
		t.Fatalf("git-svc down: status %d body %s, want 503 naming git-svc", rec.Code, rec.Body)
	}
	if rec := g.do(t, http.MethodGet, "/healthz", nil); rec.Code != http.StatusOK {
		t.Fatalf("/healthz: status %d, want 200 while an upstream is down", rec.Code)
	}
}

// The username is the client's; a huge one must not become a huge Redis key.
func TestSignInLimiterBoundsUsernameKeys(t *testing.T) {
	_, userKey := NewSignInLimiter(nil).keys("203.0.113.7", strings.Repeat("a", 1<<16))
	if len(userKey) > len("rl:git-signin-fail:user:")+maxUsernameKey {
		t.Fatalf("user key is %d bytes", len(userKey))
	}
}

// An upstream that answers but is not healthy (git-svc's /readyz-style 503)
// counts as not ready, like one that does not answer.
func TestReadyzNeedsA200(t *testing.T) {
	sick := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer sick.Close()
	u, _ := url.Parse(sick.URL)
	rec := httptest.NewRecorder()
	readyz(map[string]*url.URL{"git2": u}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", rec.Code)
	}
}

// A guesser who hangs up while the password is being checked still uses up
// one of its failures: the count must not ride on the request's context.
func TestGitFailureCountsWhenTheClientHangsUp(t *testing.T) {
	g := newGitFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, refsPath, nil).WithContext(ctx)
	req.RemoteAddr = "203.0.113.7:51234"
	req.SetBasicAuth("deniz", "wrong")
	g.h.ServeHTTP(httptest.NewRecorder(), req)

	got, err := g.mr.Get("rl:git-signin-fail:ip:203.0.113.7")
	if err != nil || got != "1" {
		t.Fatalf("failures counted for the IP = %q (%v), want 1", got, err)
	}
}

func TestGitServicesTakeOnlyTheirMethod(t *testing.T) {
	g := newGitFixture(t)
	refused := map[string]string{
		"/deniz/api.git/info/refs?service=git-upload-pack": http.MethodPost,
		"/deniz/api.git/git-upload-pack":                   http.MethodGet,
		"/deniz/api.git/git-receive-pack":                  http.MethodPut,
	}
	for p, m := range refused {
		if rec := g.do(t, m, p, basic("deniz", gitPassword)); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status %d, want 405", m, p, rec.Code)
		}
	}
	if n := len(g.gitSvc.calls()); n != 0 {
		t.Fatalf("git-svc got %d requests with the wrong method", n)
	}
	if rec := g.do(t, http.MethodPost, "/deniz/api.git/git-receive-pack", basic("deniz", gitPassword)); rec.Code != http.StatusOK {
		t.Fatalf("POST git-receive-pack: status %d, want 200", rec.Code)
	}
}

// Guesses spread over many IPs still hit the per-username limit.
func TestGitFailedSignInsAreLimitedPerUsername(t *testing.T) {
	g := newGitFixture(t)
	try := func(ip, user, pass string) int {
		req := httptest.NewRequest(http.MethodGet, refsPath, nil)
		req.RemoteAddr = ip + ":40000"
		req.SetBasicAuth(user, pass)
		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < signInFailsUser; i++ {
		ip := "198.51.100." + strconv.Itoa(i%(signInFailsPerIP-1)+1) // never an IP's limit
		if c := try(ip, "Deniz", "wrong"); c != http.StatusUnauthorized {
			t.Fatalf("failure %d: status %d, want 401", i+1, c)
		}
	}
	if c := try("192.0.2.1", "deniz", gitPassword); c != http.StatusTooManyRequests {
		t.Fatalf("after %d failures for the username: status %d, want 429", signInFailsUser, c)
	}
}

// A read-only token clones and fetches but never pushes: neither the push's
// ref advertisement nor git-receive-pack reaches git-svc (FR-17).
func TestGitPushNeedsTheWriteScope(t *testing.T) {
	g := newGitFixture(t)
	read := basic("deniz", gitReadToken)

	if rec := g.do(t, http.MethodGet, refsPath, read); rec.Code != http.StatusOK {
		t.Fatalf("fetch with a read token: status %d, want 200: %s", rec.Code, rec.Body)
	}
	if rec := g.do(t, http.MethodPost, "/deniz/api.git/git-upload-pack", read); rec.Code != http.StatusOK {
		t.Fatalf("upload-pack with a read token: status %d, want 200: %s", rec.Code, rec.Body)
	}
	before := len(g.gitSvc.calls())
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/deniz/api.git/info/refs?service=git-receive-pack"},
		{http.MethodPost, "/deniz/api.git/git-receive-pack"},
	} {
		rec := g.do(t, c.method, c.path, read)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s with a read token: status %d, want 403", c.method, c.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "write") {
			t.Fatalf("body %q should say the push needs the write scope", rec.Body)
		}
	}
	if n := len(g.gitSvc.calls()) - before; n != 0 {
		t.Fatalf("git-svc got %d push requests from a read-only token", n)
	}

	write := basic("deniz", gitPassword)
	if rec := g.do(t, http.MethodPost, "/deniz/api.git/git-receive-pack", write); rec.Code != http.StatusOK {
		t.Fatalf("push with a write token: status %d, want 200: %s", rec.Code, rec.Body)
	}
	calls := g.gitSvc.calls()
	if got := calls[len(calls)-1].Header.Get(headerRepoRole); got != "write" {
		t.Fatalf("push %s = %q, want write", headerRepoRole, got)
	}
}

const lfsOID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func (g *gitFixture) send(t *testing.T, method, target string, hdr map[string]string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.RemoteAddr = "203.0.113.7:51234"
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	return rec
}

func TestGitRoleFailureIs503AndIsNotForwarded(t *testing.T) {
	for name, level := range map[string]func(uuid.UUID, uuid.UUID, []authsvc.Scope) (string, error){
		"error": func(uuid.UUID, uuid.UUID, []authsvc.Scope) (string, error) {
			return "", errors.New("rules unreadable")
		},
		"empty": func(uuid.UUID, uuid.UUID, []authsvc.Scope) (string, error) {
			return "", nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitFixture(t)
			svc, _ := url.Parse(g.gitSvc.srv.URL)
			g.fixture = newFixture(t, func(d *Deps) {
				d.Git = &GitDeps{
					Creds: g.creds, Repos: g.repos, Limiter: NewSignInLimiter(d.Redis), GitSvc: svc,
					Level: level,
				}
			})
			rec := g.do(t, http.MethodPost, "/deniz/api.git/git-receive-pack", basic("deniz", gitPassword))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503 when the role cannot be decided", rec.Code)
			}
			if n := len(g.gitSvc.calls()); n != 0 {
				t.Fatalf("git-svc got %d requests after a role failure", n)
			}
		})
	}
}

func TestLFSRoutes(t *testing.T) {
	oidPath := "/deniz/api.git/info/lfs/objects/" + lfsOID
	batch := "/deniz/api.git/info/lfs/objects/batch"
	read := basic("deniz", gitReadToken)
	write := basic("deniz", gitPassword)

	t.Run("download with a read token", func(t *testing.T) {
		g := newGitFixture(t)
		body := []byte(`{"operation":"download","objects":[]}`)
		rec := g.send(t, http.MethodPost, batch, read, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body)
		}
		got := g.gitSvc.calls()[0]
		if got.URL.Path != "/"+g.repos.id.String()+".git/info/lfs/objects/batch" {
			t.Fatalf("path = %q", got.URL.Path)
		}
		if got.Header.Get(headerRepoRole) != "read" {
			t.Fatalf("role = %q, want read", got.Header.Get(headerRepoRole))
		}
		if want := "https://git.example.com/deniz/api.git"; got.Header.Get(headerRepoURL) != want {
			t.Fatalf("repo url = %q, want %q", got.Header.Get(headerRepoURL), want)
		}
		if !bytes.Equal(g.gitSvc.body(0), body) {
			t.Fatalf("batch body = %q", g.gitSvc.body(0))
		}
		if rec := g.do(t, http.MethodGet, oidPath, read); rec.Code != http.StatusOK {
			t.Fatalf("object download: status %d, want 200", rec.Code)
		}
	})

	t.Run("upload needs write", func(t *testing.T) {
		g := newGitFixture(t)
		before := len(g.gitSvc.calls())
		rec := g.send(t, http.MethodPost, batch, read, []byte(`{"operation":"upload"}`))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("batch upload with a read token: status %d, want 403", rec.Code)
		}
		rec = g.send(t, http.MethodPut, oidPath, read, []byte("object"))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("object upload with a read token: status %d, want 403", rec.Code)
		}
		oversized := append([]byte(`{"operation":"upload"}`), bytes.Repeat([]byte("x"), lfsBatchMax)...)
		rec = g.send(t, http.MethodPost, batch, read, oversized)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("oversized batch with a read token: status %d, want 403", rec.Code)
		}
		if n := len(g.gitSvc.calls()) - before; n != 0 {
			t.Fatalf("git-svc got %d uploads from a read-only token", n)
		}
		body := []byte(`{"operation":"upload","objects":[]}`)
		rec = g.send(t, http.MethodPost, batch, write, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("batch upload: status %d, want 200: %s", rec.Code, rec.Body)
		}
		got := g.gitSvc.calls()[0]
		if got.Header.Get(headerRepoRole) != "write" {
			t.Fatalf("role = %q, want write", got.Header.Get(headerRepoRole))
		}
		if !bytes.Equal(g.gitSvc.body(0), body) {
			t.Fatalf("batch body = %q", g.gitSvc.body(0))
		}
		payload := bytes.Repeat([]byte("x"), 128<<10)
		rec = g.send(t, http.MethodPut, oidPath, write, payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("object upload: status %d, want 200: %s", rec.Code, rec.Body)
		}
		if got := g.gitSvc.body(1); !bytes.Equal(got, payload) {
			t.Fatalf("uploaded %d bytes, want %d", len(got), len(payload))
		}
		rec = g.send(t, http.MethodPost, batch, write, oversized)
		if rec.Code != http.StatusOK {
			t.Fatalf("oversized batch with a write token: status %d, want 200", rec.Code)
		}
		if got := g.gitSvc.body(2); !bytes.Equal(got, oversized) {
			t.Fatalf("oversized body = %d bytes, want %d", len(got), len(oversized))
		}
	})

	t.Run("a client cannot choose the repo url", func(t *testing.T) {
		g := newGitFixture(t)
		hdr := write
		hdr[headerRepoURL] = "https://evil.example/other/repo.git"
		req := httptest.NewRequest(http.MethodGet, oidPath, nil)
		req.RemoteAddr = "203.0.113.7:51234"
		req.Host = "evil.example"
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body)
		}
		if want := "https://git.example.com/deniz/api.git"; g.gitSvc.calls()[0].Header.Get(headerRepoURL) != want {
			t.Fatalf("repo url = %q, want %q from GIT2_EXTERNAL_URL", g.gitSvc.calls()[0].Header.Get(headerRepoURL), want)
		}
	})

	t.Run("lfs needs the external url", func(t *testing.T) {
		g := newGitFixture(t)
		svc, _ := url.Parse(g.gitSvc.srv.URL)
		g.fixture = newFixture(t, func(d *Deps) {
			d.Git = &GitDeps{Creds: g.creds, Repos: g.repos, Limiter: NewSignInLimiter(d.Redis), GitSvc: svc}
		})
		rec := g.do(t, http.MethodGet, oidPath, read)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503 without GIT2_EXTERNAL_URL", rec.Code)
		}
		if n := len(g.gitSvc.calls()); n != 0 {
			t.Fatalf("git-svc got %d requests", n)
		}
	})

	t.Run("invalid batch json is forwarded", func(t *testing.T) {
		g := newGitFixture(t)
		rec := g.send(t, http.MethodPost, batch, read, []byte(`not json`))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want the body forwarded for git-svc to refuse", rec.Code)
		}
	})

	t.Run("an unreadable batch is not forwarded", func(t *testing.T) {
		g := newGitFixture(t)
		req := httptest.NewRequest(http.MethodPost, batch, errBody{})
		req.RemoteAddr = "203.0.113.7:51234"
		req.ContentLength = -1
		for k, v := range read {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
		if n := len(g.gitSvc.calls()); n != 0 {
			t.Fatalf("git-svc got %d requests", n)
		}
	})

	t.Run("not an object id", func(t *testing.T) {
		g := newGitFixture(t)
		if rec := g.do(t, http.MethodGet, "/deniz/api.git/info/lfs/objects/abcd", read); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", rec.Code)
		}
		if g.creds.calls.Load() != 0 {
			t.Fatal("credentials were checked for a path that is not an object")
		}
	})
}

type errBody struct{}

func (errBody) Read([]byte) (int, error) { return 0, errors.New("unreadable") }
func (errBody) Close() error             { return nil }
