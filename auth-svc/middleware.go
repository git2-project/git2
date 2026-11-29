package authsvc

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/git2-project/git2/internal/httpx"
	authjwt "github.com/git2-project/git2/internal/jwt"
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
				p, ok := checkPAT(w, r, cfg.pats, raw)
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

// checkPAT looks the token up and applies its scopes. It writes the answer
// itself when the request must stop: 401 for an unknown, revoked or expired
// token or a disabled account, 403 for a write with a read-only token, 503
// when the database cannot answer (never 401).
func checkPAT(w http.ResponseWriter, r *http.Request, pats PATVerifier, raw string) (principal, bool) {
	pat, _, err := pats.FindUsablePAT(r.Context(), HashPAT(raw))
	switch {
	case errors.Is(err, ErrPATNotFound):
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
	touchPAT(r.Context(), pats, pat.ID)
	return principal{userID: pat.UserID, pat: &pat}, true
}

// touchPAT records the use. A failure only loses last_used_at, so it is
// logged and the request goes on.
func touchPAT(ctx context.Context, pats PATVerifier, id uuid.UUID) {
	if err := pats.TouchPAT(ctx, id); err != nil {
		slog.Warn("touch personal access token", "err", err)
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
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
			next.ServeHTTP(w, r)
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
