// Package authsvc is git2's sign-in service: accounts, passwords, and the
// access/refresh token pair every other service trusts.
package authsvc

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/git2-project/git2/internal/httpx"
	authjwt "github.com/git2-project/git2/internal/jwt"
	"github.com/git2-project/git2/internal/password"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type Deps struct {
	Users UserStore
	// Setup backs /api/setup. When nil, those routes are not mounted.
	Setup SetupStore
	// Registration mounts POST /api/auth/register, self-registration, which
	// is for development only (FR-20): releases have no unauthenticated
	// account creation, and the route is not there (404). cmd/git2 sets it
	// outside prod. Off by default, so a forgotten setting never opens it.
	Registration bool
	// Providers and OIDC back OIDC sign-in; without both, the provider
	// list is empty and sign-in through a provider answers 404.
	Providers OIDCSignInStore
	OIDC      OIDCSettings
	// PATs backs /api/auth/tokens and lets PATs call /api/auth/me. When nil,
	// the token routes are not mounted and /me takes sessions only.
	PATs PATManager
	// SSHKeys backs /api/auth/ssh-keys. When nil, those routes are not mounted.
	SSHKeys SSHKeyStore
	// LDAPStore and LDAP back LDAP sign-in; without both (or without
	// settings), /api/auth/ldap says it is off and sign-in answers 404.
	LDAPStore LDAPSignInStore
	LDAP      LDAPDirectory
	JWT       *authjwt.Manager
	Redis     *redis.Client
}

type Handler struct {
	deps Deps
	// dummyHash is compared against when the email is unknown, so a login for
	// a missing account costs the same bcrypt time as a wrong password and the
	// response time does not reveal which emails are registered.
	dummyHash string
	// discovery caches OIDC discovery documents by issuer.
	discovery discoveryCache
	// oidcDeadline overrides oidcProviderDeadline in tests; zero means it.
	oidcDeadline time.Duration
}

func NewHandler(deps Deps) (*Handler, error) {
	dummy, err := password.Hash(uuid.NewString())
	if err != nil {
		return nil, err
	}
	return &Handler{deps: deps, dummyHash: dummy}, nil
}

// Register creates an active account, for development only: it is mounted
// only with Deps.Registration (FR-20). In releases accounts come from admins,
// the setup wizard, OIDC and LDAP. There is no email verification.
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req RegisterRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Normalize()
	if err := req.Validate(); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	hash, err := password.Hash(req.Password)
	if err != nil {
		slog.Error("hash password", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not process password")
		return
	}

	created, err := h.deps.Users.Create(r.Context(), User{
		Email:        req.Email,
		Username:     req.Username,
		PasswordHash: hash,
		IsActive:     true,
	})
	switch {
	case errors.Is(err, ErrEmailExists):
		httpx.Error(w, http.StatusConflict, "email already registered")
		return
	case errors.Is(err, ErrUsernameExists):
		httpx.Error(w, http.StatusConflict, "username already taken")
		return
	case err != nil:
		slog.Error("create user", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not create account")
		return
	}
	httpx.JSON(w, http.StatusCreated, toUserResponse(created))
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Normalize()
	if req.Email == "" || req.Password == "" {
		httpx.Error(w, http.StatusBadRequest, "email and password are required")
		return
	}

	u, err := h.deps.Users.FindByEmail(r.Context(), req.Email)
	if errors.Is(err, ErrNotFound) {
		password.Verify(h.dummyHash, req.Password)
		httpx.Error(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if err != nil {
		slog.Error("login: find user", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
		return
	}
	// An account made by OIDC sign-in has no password. It is checked against
	// the dummy hash, so it costs the same time as a wrong password and the
	// answer does not reveal that the email is registered.
	hash := u.PasswordHash
	if hash == "" {
		hash = h.dummyHash
	}
	if !password.Verify(hash, req.Password) || u.PasswordHash == "" {
		httpx.Error(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !u.IsActive {
		httpx.Error(w, http.StatusForbidden, "account is disabled")
		return
	}
	h.issueSession(w, r, u)
}

// issueSession signs u in: a new access token and refresh session, in the
// response headers. Password, OIDC and LDAP sign-in all end here.
func (h *Handler) issueSession(w http.ResponseWriter, r *http.Request, u User) {
	if h.issueTokens(w, r, u) {
		httpx.JSON(w, http.StatusOK, LoginResponse{Message: "login successful", User: toUserResponse(u)})
	}
}

// issueTokens starts a session and writes the token headers. On failure it
// answers 500 itself and returns false.
func (h *Handler) issueTokens(w http.ResponseWriter, r *http.Request, u User) bool {
	access, err := h.deps.JWT.IssueAccess(u.ID)
	if err != nil {
		slog.Error("issue access token", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not issue token")
		return false
	}
	refresh, err := h.startSession(r.Context(), u.ID)
	if err != nil {
		slog.Error("start session", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not issue token")
		return false
	}
	h.writeTokenHeaders(w, access, refresh)
	return true
}

// Refresh swaps a valid refresh token for a new access + refresh pair within
// the same session. Presenting an already-rotated refresh token means it was
// copied, so the whole session is killed.
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req RefreshRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil || req.RefreshToken == "" {
		httpx.Error(w, http.StatusBadRequest, "refresh_token is required")
		return
	}
	claims, err := h.deps.JWT.Parse(req.RefreshToken, authjwt.PurposeRefresh)
	if err != nil || claims.SessionID == "" {
		httpx.Error(w, http.StatusUnauthorized, "invalid or expired refresh token")
		return
	}

	sid := claims.SessionID
	u, err := h.deps.Users.FindByID(r.Context(), claims.UserID)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && !u.IsActive):
		httpx.Error(w, http.StatusUnauthorized, "account is not available")
		return
	case err != nil:
		// A database fault must not read as "signed out": clients drop their
		// tokens on a 401.
		slog.Error("refresh: find user", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not refresh, try again")
		return
	}
	var sessionStart time.Time
	if claims.SessionStart != nil {
		sessionStart = claims.SessionStart.Time
	}
	if sessionBeganBeforeDisable(u, sessionStart) {
		// This covers sessions Redis never listed (from before the per-user
		// set existed, or created by a sign-in racing the disable). Best
		// effort: the refusal does not depend on the delete.
		if err := deleteSession(r.Context(), h.deps.Redis, u.ID, sid); err != nil {
			slog.Warn("refresh: delete session from before a disable", "err", err)
		}
		httpx.Error(w, http.StatusUnauthorized, "invalid or expired refresh token")
		return
	}

	access, err := h.deps.JWT.IssueAccess(u.ID)
	if err != nil {
		slog.Error("issue access token", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not issue token")
		return
	}
	refresh, jti, err := h.deps.JWT.IssueRefresh(u.ID, sid, sessionStart)
	if err != nil {
		slog.Error("issue refresh token", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not issue token")
		return
	}

	// The new JTI becomes the only valid one before the token is handed out,
	// so a Redis failure can't leave the client holding a token the session
	// won't recognise.
	result, err := rotateSession(r.Context(), h.deps.Redis, u.ID, sid, claims.ID, jti, h.deps.JWT.RefreshExpiry())
	if err != nil {
		// Fail closed but retryable: the access token stays valid for its TTL,
		// so a blip only delays rotation instead of signing the user out.
		slog.Warn("refresh: rotate session", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not refresh, try again")
		return
	}
	if result != rotated {
		if result == tokenReused {
			slog.Warn("refresh token reuse detected, session killed", "session", sid, "user_id", claims.UserID)
		}
		// One message for both cases, so the response does not tell a token
		// holder whether the token was rotated away or the session ended.
		httpx.Error(w, http.StatusUnauthorized, "invalid or expired refresh token")
		return
	}

	h.writeTokenHeaders(w, access, refresh)
	httpx.JSON(w, http.StatusOK, messageResponse{Message: "token refreshed"})
}

// Logout revokes whatever the caller presents: the bearer access token and,
// when given, the refresh token's whole session. It always answers 200 so a
// client can force a sign-out even with tokens that are already invalid.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	var req LogoutRequest
	_ = httpx.DecodeJSON(w, r, &req)

	if raw := bearerToken(r); raw != "" {
		if claims, err := h.deps.JWT.Parse(raw, authjwt.PurposeAccess); err == nil {
			if err := revokeAccess(r.Context(), h.deps.Redis, claims.ID, time.Until(claims.ExpiresAt.Time)); err != nil {
				slog.Warn("logout: revoke access token", "err", err)
			}
		}
	}
	if req.RefreshToken != "" {
		if claims, err := h.deps.JWT.Parse(req.RefreshToken, authjwt.PurposeRefresh); err == nil && claims.SessionID != "" {
			if err := deleteSession(r.Context(), h.deps.Redis, claims.UserID, claims.SessionID); err != nil {
				slog.Warn("logout: delete session", "err", err)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, messageResponse{Message: "logged out"})
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	u, err := h.deps.Users.FindByID(r.Context(), UserID(r.Context()))
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "user not found")
		return
	case err != nil:
		// A database fault is neither "no such user" nor "signed out".
		slog.Error("me: find user", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not load your account, try again")
		return
	}
	httpx.JSON(w, http.StatusOK, toUserResponse(u))
}

// startSession mints a new session id, issues a refresh token bound to it and
// records it in Redis. A failure to record is returned so login refuses to
// hand out a refresh token that could never be rotated.
func (h *Handler) startSession(ctx context.Context, userID uuid.UUID) (string, error) {
	sid := uuid.NewString()
	refresh, jti, err := h.deps.JWT.IssueRefresh(userID, sid, time.Now())
	if err != nil {
		return "", err
	}
	if err := storeSession(ctx, h.deps.Redis, userID, sid, jti, h.deps.JWT.RefreshExpiry()); err != nil {
		return "", err
	}
	return refresh, nil
}

// writeTokenHeaders puts the tokens in response headers, never in the body:
//
//	X-Access-Token       Bearer JWT for the Authorization header
//	X-Refresh-Token      JWT for /api/auth/refresh and /api/auth/logout
//	X-Access-Expires-In  access token TTL in seconds
func (h *Handler) writeTokenHeaders(w http.ResponseWriter, access, refresh string) {
	w.Header().Set("X-Access-Token", access)
	w.Header().Set("X-Refresh-Token", refresh)
	w.Header().Set("X-Access-Expires-In", strconv.FormatInt(int64(h.deps.JWT.AccessExpiry().Seconds()), 10))
	w.Header().Set("Cache-Control", "no-store")
}

// sessionBeganBeforeDisable reports whether a session that began at start
// (zero when the token predates the claim) began before the user was last
// disabled, plus DisableGrace.
func sessionBeganBeforeDisable(u User, start time.Time) bool {
	if u.TokensValidAfter == nil {
		return false
	}
	return !start.After(u.TokensValidAfter.Add(DisableGrace))
}
