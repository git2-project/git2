package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
)

// Git over HTTPS (docs/api/gateway.md, "Git over HTTPS"): the gateway signs
// the user in with HTTP Basic auth, turns /<owner>/<repo>.git into the
// repository ID and streams the request to git-svc's Smart HTTP port. git-svc
// does not authenticate (git2-codeplane ADR 0012), so this is the only way in.

// Headers the gateway sets on Git routes. stripClientHeaders removes any
// value a client sent before these are written.
const (
	headerUserID   = "X-Git2-User-Id"
	headerRepoRole = "X-Git2-Repo-Role"
	headerRepoURL  = "X-Git2-Repo-Url"
)

// lfsBatchMax is how much of a batch body the gateway reads to see whether
// the operation is an upload. git-svc refuses a larger one; past this the
// gateway requires the write scope and forwards the body unread.
const lfsBatchMax = 1 << 20

// gitChallenge is sent with every 401 so the Git client asks for credentials.
const gitChallenge = `Basic realm="git2"`

// gitServices are the Smart HTTP paths after /<repo>.git/ and the one method
// each takes (gitprotocol-http). Anything else under a .git path is a 404:
// dumb HTTP and file reads are not served.
var gitServices = map[string]string{
	"info/refs":        http.MethodGet,
	"git-upload-pack":  http.MethodPost,
	"git-receive-pack": http.MethodPost,
}

// errRepoNotFound means the owner has no repository with that name.
var errRepoNotFound = errors.New("repository not found")

// Credentials checks a Git client's username and personal access token and
// returns the token's scopes. *authsvc.Credentials is the real one.
type Credentials interface {
	Check(ctx context.Context, username, token string) (authsvc.User, []authsvc.Scope, error)
}

// Repos finds a repository's ID from its owner and name. gitSvcRepos asks
// git-svc; it returns errRepoNotFound for an unknown repository.
type Repos interface {
	Find(ctx context.Context, ownerID uuid.UUID, name string) (uuid.UUID, error)
}

// GitDeps is what the Git route needs.
type GitDeps struct {
	Creds   Credentials
	Repos   Repos
	Limiter *SignInLimiter
	GitSvc  *url.URL // git-svc's Smart HTTP port
	// ExternalURL is the address users type (GIT2_EXTERNAL_URL). LFS batch
	// hrefs are built from it so a TLS proxy in front of the gateway still
	// gets https. Nil: LFS answers 503.
	ExternalURL *url.URL
	// Level reports the caller's role on the repository ("read", "write" or
	// "maintain"). Nil uses the owner-only rule. An error, or an empty
	// role, is 503 and the request is not forwarded (protected branches).
	Level func(userID, ownerID uuid.UUID, scopes []authsvc.Scope) (string, error)
	// IdleTimeout cuts a Git request once nothing moved either way for this
	// long. Zero means GitIdleTimeout; tests shorten it.
	IdleTimeout time.Duration
}

func (g *GitDeps) validate() error {
	if g.Creds == nil || g.Repos == nil || g.Limiter == nil || g.GitSvc == nil {
		return errors.New("gateway: Git needs Creds, Repos, Limiter and GitSvc")
	}
	return nil
}

// gitPath is a request path split as /<owner>/<repo>.git/<service>.
type gitPath struct {
	owner, repo, service string
}

// parseGitPath reports whether p is a Git route: its second segment ends in
// ".git" after a non-empty name. ok is false for every other path, which
// then goes to the API or the web apps. service may be outside gitServices;
// the caller refuses it.
func parseGitPath(p string) (gp gitPath, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) != 3 || parts[0] == "" {
		return gitPath{}, false
	}
	repo, isGit := strings.CutSuffix(parts[1], ".git")
	if !isGit || repo == "" {
		return gitPath{}, false
	}
	return gitPath{owner: parts[0], repo: repo, service: parts[2]}, true
}

// withGitRoute sends Git paths to git and everything else on. It runs after
// withCleanPath, so the path it splits is the one git-svc will see.
func withGitRoute(git http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := parseGitPath(r.URL.Path); ok {
				git.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type gitFwdKey struct{}

// gitFwd is what the proxy writes onto the request it sends to git-svc.
type gitFwd struct {
	user    uuid.UUID
	role    string
	repoURL string
}

const (
	routeGit = iota
	routeLFSBatch
	routeLFSObject
)

// classify reports which Git route service is. Locks and every other path
// are not a route: git-svc answers those itself only when we forward them,
// and locks stay 404 here.
func classify(service string) (kind int, method string, ok bool) {
	if m, known := gitServices[service]; known {
		return routeGit, m, true
	}
	if service == "info/lfs/objects/batch" {
		return routeLFSBatch, http.MethodPost, true
	}
	rest, found := strings.CutPrefix(service, "info/lfs/objects/")
	if found && oidOK(rest) {
		return routeLFSObject, "", true
	}
	return 0, "", false
}

// oidOK is a Git LFS object id: 64 lowercase hex characters.
func oidOK(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// gitHandler signs the caller in, checks the v0 access rule and forwards to
// git-svc by repository ID.
type gitHandler struct {
	deps  GitDeps
	proxy *httputil.ReverseProxy
}

func newGitHandler(d GitDeps) *gitHandler {
	if d.IdleTimeout <= 0 {
		d.IdleTimeout = GitIdleTimeout
	}
	return &gitHandler{deps: d, proxy: newGitProxy(d.GitSvc)}
}

func (h *gitHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	withIdleDeadline(h.deps.IdleTimeout, w, r, http.HandlerFunc(h.serve))
}

func (h *gitHandler) serve(w http.ResponseWriter, r *http.Request) {
	gp, _ := parseGitPath(r.URL.Path)
	kind, method, ok := classify(gp.service)
	if !ok {
		gitError(w, http.StatusNotFound, "not found")
		return
	}
	if kind == routeLFSObject {
		if r.Method != http.MethodGet && r.Method != http.MethodPut {
			w.Header().Set("Allow", "GET, PUT")
			gitError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	} else if r.Method != method {
		w.Header().Set("Allow", method)
		gitError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	user, scopes, ok := h.signIn(w, r)
	if !ok {
		return
	}
	// v0 access rule: only the owner uses a repository. Another owner looks
	// the same as a missing repository, so names do not leak.
	if !strings.EqualFold(gp.owner, user.Username) {
		gitError(w, http.StatusNotFound, "repository not found")
		return
	}
	id, err := h.deps.Repos.Find(r.Context(), user.ID, gp.repo)
	switch {
	case errors.Is(err, errRepoNotFound):
		gitError(w, http.StatusNotFound, "repository not found")
		return
	case err != nil:
		slog.Error("gateway: find repository", "request_id", requestID(r.Context()), "err", err)
		gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
		return
	}

	needsWrite := isPush(gp, r) || (kind == routeLFSObject && r.Method == http.MethodPut)
	if kind == routeLFSBatch {
		upload, err := batchUpload(r)
		if err != nil {
			slog.Error("gateway: read lfs batch", "request_id", requestID(r.Context()), "err", err)
			gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
			return
		}
		needsWrite = upload
	}
	if needsWrite && !slices.Contains(scopes, authsvc.ScopeWrite) {
		msg := "this personal access token is read-only: push needs a token with the write scope"
		if kind != routeGit {
			msg = "this personal access token is read-only: uploading needs a token with the write scope"
		}
		gitError(w, http.StatusForbidden, msg)
		return
	}

	// The owner is maintain. A personal access token caps that. When the
	// level cannot be decided the request stops here: git-svc treats a
	// missing role as write, which would let a push through.
	decide := h.deps.Level
	if decide == nil {
		decide = ownerRole
	}
	role, err := decide(user.ID, user.ID, scopes)
	if err != nil || role == "" {
		slog.Error("gateway: repository role", "request_id", requestID(r.Context()), "err", err)
		gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
		return
	}

	fwd := gitFwd{user: user.ID, role: role}
	if kind != routeGit {
		repoURL, err := clientRepoURL(h.deps.ExternalURL, gp)
		if err != nil {
			slog.Error("gateway: lfs repo url", "request_id", requestID(r.Context()), "err", err)
			gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
			return
		}
		fwd.repoURL = repoURL
	}
	out := r.Clone(context.WithValue(r.Context(), gitFwdKey{}, fwd))
	out.URL.Path = "/" + id.String() + ".git/" + gp.service
	out.URL.RawPath = ""
	h.proxy.ServeHTTP(w, out)
}

// ownerRole is repository access v0: the caller is the owner, so the level
// is maintain, capped by the token the way dash-api caps a grant. A write
// token stops at write; anything else stops at read.
func ownerRole(userID, ownerID uuid.UUID, scopes []authsvc.Scope) (string, error) {
	if userID != ownerID {
		return "", errors.New("gateway: caller is not the owner")
	}
	if slices.Contains(scopes, authsvc.ScopeWrite) {
		return "write", nil
	}
	return "read", nil
}

// clientRepoURL is the repository address git-svc puts into LFS batch
// hrefs. It is GIT2_EXTERNAL_URL plus the owner and repo, the same host as
// clone URLs. A TLS proxy in front of the gateway still yields https. The
// client's Host header is never used.
func clientRepoURL(base *url.URL, gp gitPath) (string, error) {
	if base == nil || base.Scheme == "" || base.Host == "" {
		return "", errors.New("GIT2_EXTERNAL_URL is required for Git LFS")
	}
	return base.Scheme + "://" + base.Host + "/" + gp.owner + "/" + gp.repo + ".git", nil
}

// batchUpload reports whether a batch body asks to upload. Invalid JSON is
// forwarded as a download so git-svc can answer 422. A body that cannot be
// read is an error and is not forwarded.
func batchUpload(r *http.Request) (bool, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, lfsBatchMax+1))
	if err != nil {
		return true, err
	}
	if len(body) > lfsBatchMax {
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		r.ContentLength = -1
		return true, nil
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	var probe struct {
		Operation string `json:"operation"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return false, nil
	}
	return probe.Operation == "upload", nil
}

// signIn checks HTTP Basic credentials: the username and a personal access
// token as the password. It writes the answer itself and returns false when
// the request must stop: 401 for missing or wrong credentials, 429 when too
// many sign-ins failed, 503 when the token store cannot answer (never 401, so
// the client keeps its stored credentials).
func (h *gitHandler) signIn(w http.ResponseWriter, r *http.Request) (authsvc.User, []authsvc.Scope, bool) {
	username, token, ok := r.BasicAuth()
	if !ok || username == "" {
		challenge(w)
		return authsvc.User{}, nil, false
	}
	ip := clientIP(r)
	if retry, blocked := h.deps.Limiter.Blocked(r.Context(), ip, username); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())))
		gitError(w, http.StatusTooManyRequests, "too many failed sign-ins, try again later")
		return authsvc.User{}, nil, false
	}
	user, scopes, err := h.deps.Creds.Check(r.Context(), username, token)
	switch {
	case errors.Is(err, authsvc.ErrBadCredentials):
		h.deps.Limiter.Failed(r.Context(), ip, username)
		challenge(w)
		return authsvc.User{}, nil, false
	case err != nil:
		slog.Error("gateway: git sign-in", "request_id", requestID(r.Context()), "err", err)
		gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
		return authsvc.User{}, nil, false
	}
	return user, scopes, true
}

// isPush reports whether the request is part of a push: git-receive-pack
// itself or its ref advertisement.
func isPush(gp gitPath, r *http.Request) bool {
	return gp.service == "git-receive-pack" ||
		(gp.service == "info/refs" && r.URL.Query().Get("service") == "git-receive-pack")
}

func challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", gitChallenge)
	gitError(w, http.StatusUnauthorized, "authentication required: use your username and a personal access token as the password")
}

// gitError answers in plain text: Git clients print the body to the user.
func gitError(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}

// newGitProxy is newProxy for git-svc, with three differences: the user ID
// is added, the client's Authorization (its token) is not passed on, and
// every write is flushed at once so a clone streams instead of buffering.
// There is no per-request timeout: git-svc bounds each operation (2 h) and
// each stalled read or write (5 min), and the gateway cuts a request that
// stays idle for GitIdleTimeout (withIdleDeadline).
func newGitProxy(target *url.URL) *httputil.ReverseProxy {
	p := newProxy(target)
	base := p.Rewrite
	p.Rewrite = func(pr *httputil.ProxyRequest) {
		base(pr)
		pr.Out.Header.Del("Authorization")
		fwd, ok := pr.In.Context().Value(gitFwdKey{}).(gitFwd)
		if !ok {
			return
		}
		pr.Out.Header.Set(headerUserID, fwd.user.String())
		pr.Out.Header.Set(headerRepoRole, fwd.role)
		if fwd.repoURL != "" {
			pr.Out.Header.Set(headerRepoURL, fwd.repoURL)
		}
	}
	p.FlushInterval = -1
	p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(r.Context().Err(), context.Canceled) {
			return
		}
		slog.Warn("gateway: git-svc error", "path", r.URL.Path,
			"request_id", requestID(r.Context()), "err", err)
		gitError(w, http.StatusServiceUnavailable, "service unavailable, try again")
	}
	return p
}
