package authsvc

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/git2-project/git2/internal/httpx"
	authjwt "github.com/git2-project/git2/internal/jwt"
	"github.com/git2-project/git2/internal/ratelimit"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type ctxKey struct{ name string }

var principalKey = &ctxKey{"principal"}

// principal is who made the request: a session (an access token) or a PAT.
type principal struct {
	userID uuid.UUID
	pat    *PAT // nil for a session
}

// AuthOption changes what RequireAuth accepts.
type AuthOption func(*authConfig)

type authConfig struct {
	pats PATVerifier
}

// AcceptPATs lets personal access tokens through as well as sessions, within
// their scopes: a token without the write scope may only GET and HEAD
// (docs/design/pat-v0.md). Without it, a PAT answers 403.
func AcceptPATs(v PATVerifier) AuthOption {
	return func(c *authConfig) { c.pats = v }
}

// RequireAuth demands a valid, unrevoked access token in the Authorization
// header, issued before its user was disabled (if they were), and stores the
// caller in the request context. Other services mount it in front of their
// own authenticated routes.
//
// A personal access token is accepted only with AcceptPATs. Elsewhere (the
// admin plane, token management) it answers 403, not 401: the token is not
// wrong, only used on the wrong route, and clients must not drop it.
func RequireAuth(jwtMgr *authjwt.Manager, rdb *redis.Client, opts ...AuthOption) func(http.Handler) http.Handler {
	var cfg authConfig
	for _, o := range opts {
		o(&cfg)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearerToken(r)
			if raw == "" {
				httpx.Error(w, http.StatusUnauthorized, "missing or malformed Authorization header")
				return
			}
			if IsPAT(raw) {
				if cfg.pats == nil {
					httpx.Error(w, http.StatusForbidden, "personal access tokens cannot be used here, sign in instead")
					return
				}
				p, ok := checkPAT(w, r, rdb, cfg.pats, raw)
				if !ok {
					return
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
				return
			}
			claims, err := jwtMgr.Parse(raw, authjwt.PurposeAccess)
			if err != nil {
				httpx.Error(w, http.StatusUnauthorized, "invalid or expired access token")
				return
			}
			switch checkAccess(r.Context(), rdb, claims) {
			case tokenRevoked:
				httpx.Error(w, http.StatusUnauthorized, "token has been revoked")
				return
			case userDisabled:
				httpx.Error(w, http.StatusUnauthorized, "account is not available")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, principal{userID: claims.UserID})))
		})
	}
}

// patFailLimit is how many unknown, expired or revoked PATs one client IP
// may present per patFailWindow before it gets 429. A real token cannot be
// guessed (about 238 bits), so this only stops a stream of made-up tokens
// from costing a database query each and starving the pool.
const (
	patFailLimit  = 30
	patFailWindow = time.Minute
)

// checkPAT looks the token up and applies its scopes. It writes the answer
// itself when the request must stop: 401 for an unknown, revoked or expired
// token or a disabled account, 403 for a write with a read-only token, 429
// after too many failures from this IP, 503 when the database cannot answer
// (never 401).
func checkPAT(w http.ResponseWriter, r *http.Request, rdb *redis.Client, pats PATVerifier, raw string) (principal, bool) {
	failKey := "pat-fail:" + ratelimit.ClientIP(r)
	if patFailures(r.Context(), rdb, failKey) >= patFailLimit {
		w.Header().Set("Retry-After", strconv.Itoa(int(patFailWindow.Seconds())))
		httpx.Error(w, http.StatusTooManyRequests, "too many invalid personal access tokens, try again later")
		return principal{}, false
	}
	pat, _, err := pats.FindUsablePAT(r.Context(), HashPAT(raw))
	switch {
	case errors.Is(err, ErrPATNotFound):
		countPATFailure(r.Context(), rdb, failKey)
		httpx.Error(w, http.StatusUnauthorized, "invalid, expired or revoked personal access token")
		return principal{}, false
	case err != nil:
		slog.Error("require auth: find personal access token", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not check the token, try again")
		return principal{}, false
	}
	if !safeMethod(r.Method) && !pat.Allows(ScopeWrite) {
		httpx.Error(w, http.StatusForbidden, "this personal access token is read-only")
		return principal{}, false
	}
	touchPAT(r.Context(), pats, pat)
	return principal{userID: pat.UserID, pat: &pat}, true
}

// patFailures reads the IP's failure count. Like the other limits it fails
// open: a Redis fault counts as none.
func patFailures(ctx context.Context, rdb *redis.Client, key string) int64 {
	if rdb == nil {
		return 0
	}
	n, err := rdb.Get(ctx, key).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		slog.Warn("pat failure limit: redis", "err", err)
	}
	return n
}

func countPATFailure(ctx context.Context, rdb *redis.Client, key string) {
	if rdb == nil {
		return
	}
	pipe := rdb.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, patFailWindow)
	if _, err := pipe.Exec(ctx); err != nil {
		slog.Warn("pat failure limit: redis", "err", err)
	}
}

// touchPAT records the use, at most once a minute: a token used again
// within the minute costs no write. last_used_at comes from the lookup that
// just ran. A failure only loses last_used_at, so it is logged and the
// request goes on.
func touchPAT(ctx context.Context, pats PATVerifier, p PAT) {
	if p.LastUsedAt != nil && time.Since(*p.LastUsedAt) < time.Minute {
		return
	}
	if err := pats.TouchPAT(ctx, p.ID); err != nil {
		slog.Warn("touch personal access token", "err", err)
	}
}

// safeMethod is what a read token may use: GET and HEAD only. OPTIONS is
// not needed (the web apps are same-origin, so there is no CORS preflight),
// and anything else writes.
func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead
}

// UserFinder is what RequirePermission needs to look the caller up.
// PostgresStore implements it.
type UserFinder interface {
	FindByID(ctx context.Context, id uuid.UUID) (User, error)
}

// RequirePermission lets the request through only when the caller's instance
// role grants p. It must run after RequireAuth. The role is read from the
// database on every request, never from the token, so a demotion takes
// effect at once instead of when the access token expires.
//
//	401  no authenticated caller, or the account is gone or disabled
//	403  signed in, but the role does not grant p
//	503  the database could not be reached (never 401: clients drop tokens on 401)
func RequirePermission(users UserFinder, p Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := UserID(r.Context())
			if id == uuid.Nil {
				httpx.Error(w, http.StatusUnauthorized, "authentication required")
				return
			}
			u, err := users.FindByID(r.Context(), id)
			switch {
			case errors.Is(err, ErrNotFound) || (err == nil && !u.IsActive):
				httpx.Error(w, http.StatusUnauthorized, "account is not available")
				return
			case err != nil:
				slog.Error("require permission: find user", "err", err)
				httpx.Error(w, http.StatusServiceUnavailable, "could not check permissions, try again")
				return
			}
			if !Can(u.Role, p) {
				httpx.Error(w, http.StatusForbidden, "your role does not allow this")
				return
			}
			// The caller, as just read: Audit names them without a second
			// lookup.
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey, u)))
		})
	}
}

// UserID returns the authenticated user's id, or uuid.Nil outside RequireAuth.
func UserID(ctx context.Context) uuid.UUID {
	p, _ := ctx.Value(principalKey).(principal)
	return p.userID
}

// TokenScopes returns the scopes of the PAT that made the request, and false
// for a session, which is not limited by scopes.
func TokenScopes(ctx context.Context) ([]Scope, bool) {
	p, _ := ctx.Value(principalKey).(principal)
	if p.pat == nil {
		return nil, false
	}
	return slices.Clone(p.pat.Scopes), true
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
}
