package authsvc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

// OIDC sign-in (FR-22, UC-06, docs/design/oidc-v0.md):
//
//	start     → binding cookie; state, nonce, PKCE verifier, return_to and the
//	            cookie's hash in Redis; redirect to the provider
//	callback  → check state, cookie, code and ID token; find, link or create
//	            the account; redirect to the web app with a one-time handoff code
//	exchange  → check the code and the cookie; tokens in the usual headers,
//	            return_to in the body
//
// Tokens never appear in a URL, and every failure comes back to the sign-in
// page as ?sso_error=<reason>. The binding cookie ties the flow to the
// browser that started it (login CSRF, RFC 9700 §4.7.1): a callback or
// handoff link sent to someone else fails in their browser.

// OIDCSignInStore is what sign-in needs from persistence. PostgresStore
// implements it.
type OIDCSignInStore interface {
	ListOIDCProviders(ctx context.Context, enabledOnly bool) ([]OIDCProvider, error)
	FindOIDCProviderBySlug(ctx context.Context, slug string) (OIDCProvider, error)
	FindUserByIdentity(ctx context.Context, providerID uuid.UUID, subject string) (User, error)
	LinkIdentity(ctx context.Context, p OIDCProvider, subject string, userID uuid.UUID, email string) error
	CreateUserWithIdentity(ctx context.Context, u User, p OIDCProvider, subject, email string) (User, error)
	TouchIdentity(ctx context.Context, providerID uuid.UUID, subject, email string) error
}

const (
	oidcStatePrefix   = "oidc-state:"
	oidcHandoffPrefix = "oidc-handoff:"
	oidcStateTTL      = 10 * time.Minute
	oidcHandoffTTL    = 60 * time.Second

	// oidcCookie binds a sign-in to the browser. Only its SHA-256 is kept,
	// with the state and the handoff code.
	oidcCookie     = "git2_oidc"
	oidcCookiePath = "/api/auth/oidc"

	// oidcProviderDeadline bounds all calls to the provider in one request
	// (discovery, token, JWKS), inside the gateway's 30 s limit, so a slow
	// provider ends in provider_unavailable rather than a gateway error.
	oidcProviderDeadline = 20 * time.Second
	// oidcDiscoveryTTL is how long a provider's discovery document (and the
	// signing keys go-oidc caches with it) is reused.
	oidcDiscoveryTTL = 5 * time.Minute
)

// The reasons a sign-in comes back with, in ?sso_error=.
const (
	ssoCancelled           = "cancelled"
	ssoProviderUnavailable = "provider_unavailable"
	ssoAccountDisabled     = "account_disabled"
	ssoEmailInUse          = "email_in_use"
	ssoEmailUnverified     = "email_unverified"
	ssoExpired             = "expired"
	ssoFailed              = "failed"
)

// oidcState is what start keeps for callback, under oidc-state:<state>.
type oidcState struct {
	Slug     string `json:"slug"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	ReturnTo string `json:"return_to"`
	Binding  string `json:"binding"` // SHA-256 of the binding cookie, hex
}

// oidcHandoff is what callback keeps for exchange, under oidc-handoff:<code>.
type oidcHandoff struct {
	UserID   uuid.UUID `json:"user_id"`
	ReturnTo string    `json:"return_to"`
	Binding  string    `json:"binding"`
}

// OIDCExchangeResponse is the contract's OidcExchangeResponse: the answer of
// /auth/login, and where the sign-in started.
type OIDCExchangeResponse struct {
	LoginResponse
	ReturnTo string `json:"return_to"`
}

type SignInProvider struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
}

// OIDCProviders lists the enabled providers for the sign-in buttons. With
// OIDC off the list is empty.
func (h *Handler) OIDCProviders(w http.ResponseWriter, r *http.Request) {
	out := []SignInProvider{}
	if h.oidcOn() {
		ps, err := h.deps.Providers.ListOIDCProviders(r.Context(), true)
		if err != nil {
			slog.Error("oidc: list providers", "err", err)
			httpx.Error(w, http.StatusServiceUnavailable, "could not list sign-in providers, try again")
			return
		}
		for _, p := range ps {
			out = append(out, SignInProvider{Slug: p.Slug, DisplayName: p.DisplayName})
		}
		slices.SortFunc(out, func(a, b SignInProvider) int { return strings.Compare(a.DisplayName, b.DisplayName) })
	}
	httpx.JSON(w, http.StatusOK, map[string][]SignInProvider{"providers": out})
}

// OIDCStart sends the browser to the provider.
func (h *Handler) OIDCStart(w http.ResponseWriter, r *http.Request) {
	returnTo, ok := checkReturnTo(r.URL.Query().Get("return_to"))
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "return_to must be a path on this instance")
		return
	}
	p, ok, err := h.enabledProvider(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		// A database fault is not "no such provider" (#41 review).
		ssoRedirect(w, r, returnTo, ssoFailed)
		return
	}
	if !ok {
		// A browser navigation: a sign-in page loaded before an admin
		// disabled the provider must not end on a JSON error (#92 review).
		ssoRedirect(w, r, returnTo, ssoFailed)
		return
	}
	pctx, cancel := context.WithTimeout(r.Context(), h.providerDeadline())
	defer cancel()
	_, cfg, err := h.providerClient(pctx, p)
	if err != nil {
		slog.Warn("oidc: provider unavailable at start", "provider", p.Slug, "err", err)
		ssoRedirect(w, r, returnTo, ssoProviderUnavailable)
		return
	}

	// A sign-in still running in another tab keeps its cookie, so both
	// finish; the cookie is sent again either way, with a fresh 10 minutes.
	binding, ok := bindingCookie(r)
	if !ok {
		binding = randomToken()
	}
	st := oidcState{Slug: p.Slug, Nonce: randomToken(), Verifier: oauth2.GenerateVerifier(), ReturnTo: returnTo, Binding: bindingHash(binding)}
	state := randomToken()
	data, _ := json.Marshal(st)
	if err := h.deps.Redis.Set(r.Context(), oidcStatePrefix+state, data, oidcStateTTL).Err(); err != nil {
		slog.Error("oidc: store state", "err", err)
		ssoRedirect(w, r, returnTo, ssoFailed)
		return
	}
	h.setBindingCookie(w, binding)
	http.Redirect(w, r, cfg.AuthCodeURL(state, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), http.StatusFound)
}

// OIDCCallback is where the provider sends the browser back.
func (h *Handler) OIDCCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		ssoRedirect(w, r, "/", ssoFailed)
		return
	}
	// The state works once: GETDEL, so a replayed callback finds nothing.
	raw, err := h.deps.Redis.GetDel(r.Context(), oidcStatePrefix+state).Bytes()
	if errors.Is(err, redis.Nil) {
		// Unknown, used or older than 10 minutes.
		ssoRedirect(w, r, "/", ssoExpired)
		return
	}
	var st oidcState
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	if err != nil {
		slog.Error("oidc: read state", "err", err)
		ssoRedirect(w, r, "/", ssoFailed)
		return
	}
	// Started in another browser: someone sent this link. The state is used
	// up either way.
	if !bindingMatches(r, st.Binding) {
		slog.Warn("oidc: callback from a browser that did not start the sign-in", "provider", st.Slug)
		ssoRedirect(w, r, st.ReturnTo, ssoExpired)
		return
	}
	if st.Slug != chi.URLParam(r, "slug") {
		ssoRedirect(w, r, st.ReturnTo, ssoFailed)
		return
	}
	if e := q.Get("error"); e != "" {
		reason := ssoFailed
		if e == "access_denied" {
			reason = ssoCancelled
		}
		ssoRedirect(w, r, st.ReturnTo, reason)
		return
	}
	code := q.Get("code")
	p, ok, err := h.enabledProvider(r.Context(), st.Slug)
	if code == "" || !ok || err != nil {
		ssoRedirect(w, r, st.ReturnTo, ssoFailed)
		return
	}

	pctx, cancel := context.WithTimeout(r.Context(), h.providerDeadline())
	defer cancel()
	claims, reason := h.verifyCallback(pctx, p, code, st)
	if reason != "" {
		ssoRedirect(w, r, st.ReturnTo, reason)
		return
	}
	u, reason := h.resolveOIDCUser(r.Context(), p, claims)
	if reason != "" {
		ssoRedirect(w, r, st.ReturnTo, reason)
		return
	}
	// Refused after the provider accepted the user (UC-06 E3).
	if !u.IsActive {
		ssoRedirect(w, r, st.ReturnTo, ssoAccountDisabled)
		return
	}

	handoff := randomToken()
	data, _ := json.Marshal(oidcHandoff{UserID: u.ID, ReturnTo: st.ReturnTo, Binding: st.Binding})
	if err := h.deps.Redis.Set(r.Context(), oidcHandoffPrefix+handoff, data, oidcHandoffTTL).Err(); err != nil {
		slog.Error("oidc: store handoff code", "err", err)
		ssoRedirect(w, r, st.ReturnTo, ssoFailed)
		return
	}
	// return_to stays out of the URL: /exchange returns it, so the web app
	// never goes where its own address bar says.
	http.Redirect(w, r, signInPage(st.ReturnTo)+"/callback?"+url.Values{"code": {handoff}}.Encode(), http.StatusSeeOther)
}

type exchangeRequest struct {
	Code string `json:"code"`
}

// OIDCExchange trades a one-time handoff code for a token pair.
func (h *Handler) OIDCExchange(w http.ResponseWriter, r *http.Request) {
	var req exchangeRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil || req.Code == "" || len(req.Code) > 128 {
		httpx.Error(w, http.StatusBadRequest, "code is required")
		return
	}
	// GETDEL first: a code tried from the wrong browser is used up too.
	raw, err := h.deps.Redis.GetDel(r.Context(), oidcHandoffPrefix+req.Code).Bytes()
	if errors.Is(err, redis.Nil) {
		httpx.Error(w, http.StatusUnauthorized, msgInvalidHandoff)
		return
	}
	if err != nil {
		slog.Error("oidc: read handoff code", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
		return
	}
	var ho oidcHandoff
	if err := json.Unmarshal(raw, &ho); err != nil || ho.UserID == uuid.Nil {
		httpx.Error(w, http.StatusUnauthorized, msgInvalidHandoff)
		return
	}
	if !bindingMatches(r, ho.Binding) {
		slog.Warn("oidc: handoff code from a browser that did not start the sign-in")
		httpx.Error(w, http.StatusUnauthorized, msgInvalidHandoff)
		return
	}
	u, err := h.deps.Users.FindByID(r.Context(), ho.UserID)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && !u.IsActive):
		httpx.Error(w, http.StatusUnauthorized, "account is not available")
		return
	case err != nil:
		slog.Error("oidc: find user", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
		return
	}
	// The binding cookie stays: a sign-in in another tab may still need it,
	// and it is worthless once its states and codes are used.
	if !h.issueTokens(w, r, u) {
		return
	}
	httpx.JSON(w, http.StatusOK, OIDCExchangeResponse{
		LoginResponse: LoginResponse{Message: "login successful", User: toUserResponse(u)},
		ReturnTo:      ho.ReturnTo,
	})
}

const msgInvalidHandoff = "invalid or expired sign-in code"

// bindingCookie returns the browser's binding cookie if it is well formed:
// 32 random bytes, base64url.
func bindingCookie(r *http.Request) (string, bool) {
	c, err := r.Cookie(oidcCookie)
	if err != nil || len(c.Value) != 43 {
		return "", false
	}
	if b, err := base64.RawURLEncoding.DecodeString(c.Value); err != nil || len(b) != 32 {
		return "", false
	}
	return c.Value, true
}

func bindingHash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

// bindingMatches is true when the request carries the cookie whose hash was
// stored. A missing hash never matches.
func bindingMatches(r *http.Request, want string) bool {
	v, ok := bindingCookie(r)
	return ok && want != "" && subtle.ConstantTimeCompare([]byte(bindingHash(v)), []byte(want)) == 1
}

// setBindingCookie sends the cookie. Secure follows GIT2_EXTERNAL_URL, never
// X-Forwarded-Proto: behind the gateway the request itself is plain HTTP.
func (h *Handler) setBindingCookie(w http.ResponseWriter, v string) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcCookie,
		Value:    v,
		Path:     oidcCookiePath,
		MaxAge:   int(oidcStateTTL / time.Second),
		HttpOnly: true,
		Secure:   h.deps.OIDC.ExternalURL != nil && h.deps.OIDC.ExternalURL.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) providerDeadline() time.Duration {
	if h.oidcDeadline > 0 {
		return h.oidcDeadline
	}
	return oidcProviderDeadline
}

func (h *Handler) oidcOn() bool { return h.deps.Providers != nil && h.deps.OIDC.On() }

// enabledProvider finds an enabled provider by slug: false when there is
// none (or it is disabled, or OIDC is off), an error on a database fault,
// which is logged. Callers must not answer a fault like an unknown provider.
func (h *Handler) enabledProvider(ctx context.Context, slug string) (OIDCProvider, bool, error) {
	if !h.oidcOn() {
		return OIDCProvider{}, false, nil
	}
	p, err := h.deps.Providers.FindOIDCProviderBySlug(ctx, slug)
	switch {
	case errors.Is(err, ErrProviderNotFound):
		return OIDCProvider{}, false, nil
	case err != nil:
		slog.Error("oidc: find provider", "provider", slug, "err", err)
		return OIDCProvider{}, false, err
	}
	return p, p.Enabled, nil
}

// providerClient gets the provider's discovery document (cached for
// oidcDiscoveryTTL) and builds the OAuth2 client for it.
func (h *Handler) providerClient(ctx context.Context, p OIDCProvider) (*oidc.Provider, *oauth2.Config, error) {
	secret, err := h.deps.OIDC.ClientSecret(p)
	if err != nil {
		return nil, nil, err
	}
	prov, err := h.discover(ctx, p.Issuer)
	if err != nil {
		return nil, nil, err
	}
	return prov, &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: secret,
		Endpoint:     prov.Endpoint(),
		RedirectURL:  h.deps.OIDC.RedirectURI(p.Slug),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}, nil
}

// discover returns the issuer's provider, from the cache or freshly fetched.
// A fetched document must pass the https rule for its endpoints
// (checkEndpoints), so one that changed after the provider was saved cannot
// move the code, the secret or the keys to http. Failures are not cached.
func (h *Handler) discover(ctx context.Context, issuer string) (*oidc.Provider, error) {
	h.discovery.mu.Lock()
	e, ok := h.discovery.byIssuer[issuer]
	h.discovery.mu.Unlock()
	if ok && time.Now().Before(e.until) {
		return e.prov, nil
	}
	prov, err := oidc.NewProvider(h.providerContext(ctx), issuer)
	if err != nil {
		return nil, err
	}
	if err := h.deps.OIDC.checkEndpoints(prov); err != nil {
		return nil, err
	}
	h.discovery.mu.Lock()
	if h.discovery.byIssuer == nil {
		h.discovery.byIssuer = map[string]discovered{}
	}
	h.discovery.byIssuer[issuer] = discovered{prov: prov, until: time.Now().Add(oidcDiscoveryTTL)}
	h.discovery.mu.Unlock()
	return prov, nil
}

// discoveryCache keeps providers by issuer. go-oidc's Provider also caches
// the signing keys, so a cached one saves the JWKS fetch too.
type discoveryCache struct {
	mu       sync.Mutex
	byIssuer map[string]discovered
}

type discovered struct {
	prov  *oidc.Provider
	until time.Time
}

// providerContext makes go-oidc and oauth2 use the configured HTTP client.
func (h *Handler) providerContext(ctx context.Context) context.Context {
	c := h.deps.OIDC.httpClient()
	return context.WithValue(oidc.ClientContext(ctx, c), oauth2.HTTPClient, c)
}

// oidcClaims are the ID token claims sign-in reads besides sub.
type oidcClaims struct {
	Subject           string
	Email             string
	EmailVerified     bool
	PreferredUsername string
}

// verifyCallback trades the code for an ID token and checks it: signature,
// issuer, audience and expiry (go-oidc), and the nonce from start. It
// returns the claims, or the sso_error reason.
func (h *Handler) verifyCallback(ctx context.Context, p OIDCProvider, code string, st oidcState) (oidcClaims, string) {
	prov, cfg, err := h.providerClient(ctx, p)
	if err != nil {
		slog.Warn("oidc: provider unavailable at callback", "provider", p.Slug, "err", err)
		return oidcClaims{}, ssoProviderUnavailable
	}
	pctx := h.providerContext(ctx)
	tok, err := cfg.Exchange(pctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		// The provider answered and refused, or it could not be reached.
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			slog.Warn("oidc: code exchange refused", "provider", p.Slug, "err", err)
			return oidcClaims{}, ssoFailed
		}
		slog.Warn("oidc: token endpoint unavailable", "provider", p.Slug, "err", err)
		return oidcClaims{}, ssoProviderUnavailable
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		slog.Warn("oidc: token response has no id_token", "provider", p.Slug)
		return oidcClaims{}, ssoFailed
	}
	idt, err := prov.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(pctx, rawID)
	if err != nil {
		if ctx.Err() != nil {
			// The deadline ran out fetching the signing keys.
			slog.Warn("oidc: provider too slow", "provider", p.Slug, "err", err)
			return oidcClaims{}, ssoProviderUnavailable
		}
		slog.Warn("oidc: id token refused", "provider", p.Slug, "err", err)
		return oidcClaims{}, ssoFailed
	}
	if idt.Nonce != st.Nonce {
		slog.Warn("oidc: id token nonce does not match", "provider", p.Slug)
		return oidcClaims{}, ssoFailed
	}
	var c struct {
		Email             string          `json:"email"`
		EmailVerified     json.RawMessage `json:"email_verified"`
		PreferredUsername string          `json:"preferred_username"`
	}
	if err := idt.Claims(&c); err != nil || idt.Subject == "" {
		slog.Warn("oidc: id token claims", "provider", p.Slug, "err", err)
		return oidcClaims{}, ssoFailed
	}
	// Some providers send email_verified as the string "true".
	verified, _ := strconv.ParseBool(strings.Trim(string(c.EmailVerified), `"`))
	return oidcClaims{Subject: idt.Subject, Email: c.Email, EmailVerified: verified, PreferredUsername: c.PreferredUsername}, ""
}

// resolveOIDCUser finds the account an identity belongs to
// (docs/design/oidc-v0.md, "Which account the identity belongs to"):
//
//  1. a known identity: its account;
//  2. a verified email that matches an account with the user role and no
//     password: link the identity to it;
//  3. a verified email that no account has: create an account and link it;
//  4. anything else is refused, nothing is created or linked:
//     - an admin account has the email (email_in_use): v0 never links one
//     automatically;
//     - an account has the email, but it is not verified (email_in_use), or
//     anyone who can set that address at the provider could take it over;
//     - the account has a password (email_in_use): whoever set it, possibly
//     someone who registered the address before its owner's first sign-in,
//     would keep signing in with it (#96);
//     - the account is already linked to another sub here (email_in_use);
//     - no account has it and it is not verified (email_unverified), or the
//     real owner, verified at another provider, would later be linked into
//     an account someone else can still enter.
//
// It returns the account, or the sso_error reason.
func (h *Handler) resolveOIDCUser(ctx context.Context, p OIDCProvider, c oidcClaims) (User, string) {
	store := h.deps.Providers
	email := normalizeEmail(c.Email)

	u, err := store.FindUserByIdentity(ctx, p.ID, c.Subject)
	if err == nil {
		if err := store.TouchIdentity(ctx, p.ID, c.Subject, email); err != nil {
			slog.Warn("oidc: touch identity", "err", err)
		}
		return u, ""
	}
	if !errors.Is(err, ErrNotFound) {
		slog.Error("oidc: find identity", "err", err)
		return User{}, ssoFailed
	}

	if err := validateEmail(email); err != nil {
		slog.Warn("oidc: provider gave no usable email", "provider", p.Slug, "err", err)
		return User{}, ssoFailed
	}
	existing, err := h.deps.Users.FindByEmail(ctx, email)
	switch {
	case err == nil:
		if !c.EmailVerified {
			return User{}, ssoEmailInUse
		}
		if existing.Role == RoleAdmin {
			slog.Info("oidc: not linking an admin account by email", "provider", p.Slug, "user_id", existing.ID)
			return User{}, ssoEmailInUse
		}
		if existing.PasswordHash != "" {
			slog.Info("oidc: not linking an account with a password by email", "provider", p.Slug, "user_id", existing.ID)
			return User{}, ssoEmailInUse
		}
		if err := store.LinkIdentity(ctx, p, c.Subject, existing.ID, email); err != nil {
			if errors.Is(err, ErrIdentityTaken) {
				// The account already has another identity at this provider.
				return User{}, ssoEmailInUse
			}
			if errors.Is(err, ErrProviderChanged) {
				slog.Warn("oidc: provider changed during sign-in, not linking", "provider", p.Slug)
				return User{}, ssoFailed
			}
			slog.Error("oidc: link identity", "err", err)
			return User{}, ssoFailed
		}
		return existing, ""
	case !errors.Is(err, ErrNotFound):
		slog.Error("oidc: find user by email", "err", err)
		return User{}, ssoFailed
	}

	if !c.EmailVerified {
		return User{}, ssoEmailUnverified
	}
	for _, name := range usernameCandidates(c.PreferredUsername, email) {
		// No password: the account signs in through its providers only.
		created, err := store.CreateUserWithIdentity(ctx, User{
			Email: email, Username: name, IsActive: true, Role: RoleUser,
		}, p, c.Subject, email)
		switch {
		case err == nil:
			return created, ""
		case errors.Is(err, ErrUsernameExists):
			continue
		case errors.Is(err, ErrIdentityTaken):
			// A concurrent first sign-in with the same identity won.
			if u, err := store.FindUserByIdentity(ctx, p.ID, c.Subject); err == nil {
				return u, ""
			}
			return User{}, ssoFailed
		case errors.Is(err, ErrEmailExists):
			// Another account took the email meanwhile.
			return User{}, ssoEmailInUse
		case errors.Is(err, ErrProviderChanged):
			slog.Warn("oidc: provider changed during sign-in, not creating", "provider", p.Slug)
			return User{}, ssoFailed
		default:
			slog.Error("oidc: create user", "err", err)
			return User{}, ssoFailed
		}
	}
	slog.Warn("oidc: no free username", "provider", p.Slug, "email", email)
	return User{}, ssoFailed
}

// usernameCandidates lists usernames to try for a new account, in order:
// the provider's preferred_username, then the part of the email before "@",
// each cleaned to the username rule, then each with -2, -3, ... appended.
// "user" is the base only when neither gives a usable name.
func usernameCandidates(preferred, email string) []string {
	var bases []string
	for _, s := range []string{preferred, email[:max(0, strings.IndexByte(email, '@'))]} {
		if b := cleanUsername(s); b != "" && validateUsername(b) == nil && !slices.Contains(bases, b) {
			bases = append(bases, b)
		}
	}
	if len(bases) == 0 {
		bases = []string{"user"}
	}
	out := slices.Clone(bases)
	for n := 2; n <= 20; n++ {
		for _, b := range bases {
			suffix := "-" + strconv.Itoa(n)
			if name := strings.TrimRight(b[:min(len(b), 39-len(suffix))], "-_") + suffix; validateUsername(name) == nil {
				out = append(out, name)
			}
		}
	}
	return out
}

// cleanUsername lowercases s and turns it into the username alphabet: other
// characters become "-", runs of "-" collapse, and the name starts with a
// letter or digit. "" when fewer than 3 characters are left.
func cleanUsername(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			if !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	name := strings.TrimLeft(b.String(), "-_")
	name = strings.TrimRight(name[:min(len(name), 39)], "-")
	if len(name) < 3 {
		return ""
	}
	return name
}

// checkReturnTo accepts a path on this instance: one leading "/", not "//"
// or "/\" (which browsers read as another host), no control characters.
// "" means "/".
func checkReturnTo(s string) (string, bool) {
	if s == "" {
		return "/", true
	}
	if len(s) > 2048 || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

// signInPage is the sign-in page of the plane returnTo belongs to.
func signInPage(returnTo string) string {
	if returnTo == "/admin" || strings.HasPrefix(returnTo, "/admin/") {
		return "/admin/sign-in"
	}
	return "/sign-in"
}

// ssoRedirect sends the browser back to the sign-in page with the reason.
func ssoRedirect(w http.ResponseWriter, r *http.Request, returnTo, reason string) {
	http.Redirect(w, r, signInPage(returnTo)+"?"+url.Values{"sso_error": {reason}}.Encode(), http.StatusSeeOther)
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	return base64.RawURLEncoding.EncodeToString(b)
}
