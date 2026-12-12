package authsvc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	authjwt "github.com/git2-project/git2/internal/jwt"
	"github.com/git2-project/git2/internal/secretbox"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// ---- a fake OIDC provider ------------------------------------------------

// fakeIDP is an OIDC provider in the test: discovery, signing keys and a
// token endpoint that checks the client secret, the redirect URI and the
// PKCE verifier, and answers with an RS256-signed ID token.
type fakeIDP struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu    sync.Mutex
	codes map[string]idpGrant

	// Faults a test can switch on.
	otherKey     *rsa.PrivateKey // sign ID tokens with a key not in the JWKS
	wrongNonce   bool
	wrongAud     bool
	noIDToken    bool
	tokenRefuses bool
	tokenDelay   time.Duration // answer the token request this late
	httpJWKS     bool          // name an http jwks_uri in the discovery document
	discoveries  int           // discovery documents served
}

type idpGrant struct {
	nonce, challenge, redirectURI string
	claims                        map[string]any
}

const idpClientID, idpSecret = "git2", "s3cret-client"

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &fakeIDP{t: t, key: key, codes: map[string]idpGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		idp.mu.Lock()
		idp.discoveries++
		jwks := idp.srv.URL + "/keys"
		if idp.httpJWKS {
			jwks = strings.Replace(jwks, "https://", "http://", 1)
		}
		idp.mu.Unlock()
		writeJSON(w, map[string]any{
			"issuer":                                idp.srv.URL,
			"authorization_endpoint":                idp.srv.URL + "/authorize",
			"token_endpoint":                        idp.srv.URL + "/token",
			"jwks_uri":                              jwks,
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", idp.token)
	idp.srv = httptest.NewTLSServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// authorize plays the user signing in at the provider: it reads the
// authorization request git2 sent the browser to, and returns the code the
// provider would send back.
func (idp *fakeIDP) authorize(authURL string, claims map[string]any) (code, state string) {
	idp.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil || !strings.HasPrefix(authURL, idp.srv.URL+"/authorize") {
		idp.t.Fatalf("start redirected to %q, not to the provider", authURL)
	}
	q := u.Query()
	if q.Get("client_id") != idpClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		!strings.Contains(q.Get("scope"), "openid") || q.Get("nonce") == "" || q.Get("state") == "" {
		idp.t.Fatalf("bad authorization request: %s", u.RawQuery)
	}
	code = randomToken()
	idp.mu.Lock()
	idp.codes[code] = idpGrant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri"), claims: claims}
	idp.mu.Unlock()
	return code, q.Get("state")
}

func (idp *fakeIDP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	idp.mu.Lock()
	g, found := idp.codes[r.PostForm.Get("code")]
	delete(idp.codes, r.PostForm.Get("code"))
	refuse, delay := idp.tokenRefuses, idp.tokenDelay
	idp.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}

	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case refuse, !found:
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	case id != idpClientID || secret != idpSecret:
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	case base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant", "error_description": "PKCE verifier does not match"})
		return
	case r.PostForm.Get("redirect_uri") != g.redirectURI:
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant", "error_description": "redirect_uri"})
		return
	}

	claims := jwt.MapClaims{"iss": idp.srv.URL, "aud": idpClientID, "nonce": g.nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
	for k, v := range g.claims {
		claims[k] = v
	}
	if idp.wrongNonce {
		claims["nonce"] = "not-the-nonce"
	}
	if idp.wrongAud {
		claims["aud"] = "someone-else"
	}
	key := idp.key
	if idp.otherKey != nil {
		key = idp.otherKey
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(key)
	if err != nil {
		idp.t.Errorf("sign id token: %v", err)
	}
	resp := map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": signed}
	if idp.noIDToken {
		delete(resp, "id_token")
	}
	writeJSON(w, resp)
}

// ---- a store with providers and identities --------------------------------

type identityKey struct {
	provider uuid.UUID
	subject  string
}

// oidcMemStore adds providers and identities to memStore, with the rules of
// the auth_svc tables.
type oidcMemStore struct {
	*memStore
	providers  []OIDCProvider
	identities map[identityKey]uuid.UUID
	// beforeLink runs just before an identity is linked, to change the
	// provider in the middle of a sign-in.
	beforeLink func()
	// findFail, when set, is what FindOIDCProviderBySlug returns.
	findFail error
}

// unchangedLocked plays providerUnchanged: the provider must still have the
// issuer and client ID the sign-in used, and be enabled.
func (s *oidcMemStore) unchangedLocked(p OIDCProvider) error {
	for _, cur := range s.providers {
		if cur.ID == p.ID && cur.Issuer == p.Issuer && cur.ClientID == p.ClientID && cur.Enabled {
			return nil
		}
	}
	return ErrProviderChanged
}

func (s *oidcMemStore) runBeforeLink() {
	if s.beforeLink != nil {
		s.beforeLink()
	}
}

func (s *oidcMemStore) ListOIDCProviders(_ context.Context, enabledOnly bool) ([]OIDCProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []OIDCProvider
	for _, p := range s.providers {
		if p.Enabled || !enabledOnly {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *oidcMemStore) FindOIDCProviderBySlug(_ context.Context, slug string) (OIDCProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findFail != nil {
		return OIDCProvider{}, s.findFail
	}
	for _, p := range s.providers {
		if p.Slug == slug {
			return p, nil
		}
	}
	return OIDCProvider{}, ErrProviderNotFound
}

func (s *oidcMemStore) FindUserByIdentity(_ context.Context, providerID uuid.UUID, subject string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.identities[identityKey{providerID, subject}]; ok {
		return s.users[id], nil
	}
	return User{}, ErrNotFound
}

func (s *oidcMemStore) linkLocked(providerID uuid.UUID, subject string, userID uuid.UUID) error {
	for k, u := range s.identities {
		if k == (identityKey{providerID, subject}) || (k.provider == providerID && u == userID) {
			return ErrIdentityTaken
		}
	}
	s.identities[identityKey{providerID, subject}] = userID
	return nil
}

func (s *oidcMemStore) LinkIdentity(_ context.Context, p OIDCProvider, subject string, userID uuid.UUID, _ string) error {
	s.runBeforeLink()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unchangedLocked(p); err != nil {
		return err
	}
	return s.linkLocked(p.ID, subject, userID)
}

func (s *oidcMemStore) CreateUserWithIdentity(_ context.Context, u User, p OIDCProvider, subject, _ string) (User, error) {
	s.runBeforeLink()
	s.mu.Lock()
	defer s.mu.Unlock()
	providerID := p.ID
	if err := s.unchangedLocked(p); err != nil {
		return User{}, err
	}
	if _, ok := s.identities[identityKey{providerID, subject}]; ok {
		return User{}, ErrIdentityTaken
	}
	created, err := s.createLocked(u)
	if err != nil {
		return User{}, err
	}
	s.identities[identityKey{providerID, subject}] = created.ID
	return created, nil
}

func (s *oidcMemStore) TouchIdentity(context.Context, uuid.UUID, string, string) error { return nil }

// ---- harness ---------------------------------------------------------------

type oidcHarness struct {
	*harness
	handler  *Handler
	store    *oidcMemStore
	idp      *fakeIDP
	provider OIDCProvider
	// cookies is the browser's cookie jar for /api/auth/oidc.
	cookies map[string]string
}

func newOIDCHarness(t *testing.T) *oidcHarness {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	key := make([]byte, secretbox.KeySize)
	_, _ = rand.Read(key)
	box, err := secretbox.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := url.Parse("https://git.example.test")
	idp := newFakeIDP(t)
	settings := OIDCSettings{Box: box, ExternalURL: ext, HTTPClient: idp.srv.Client()}

	store := &oidcMemStore{memStore: newMemStore(), identities: map[identityKey]uuid.UUID{}}
	p := OIDCProvider{ID: uuid.New(), Slug: "company", DisplayName: "Company SSO", Issuer: idp.srv.URL, ClientID: idpClientID, Enabled: true}
	if p.SealedSecret, err = settings.SealClientSecret(p.ID, idpSecret); err != nil {
		t.Fatal(err)
	}
	store.providers = []OIDCProvider{p}

	jwtMgr := authjwt.NewManager("test-secret-that-is-at-least-32-chars", time.Minute, time.Hour)
	h, err := NewHandler(Deps{Users: store, Providers: store, OIDC: settings, JWT: jwtMgr, Redis: rdb})
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Route("/api", h.Mount)
	return &oidcHarness{
		harness:  &harness{t: t, router: r, store: store.memStore, jwt: jwtMgr, redis: rdb, mr: mr},
		handler:  h,
		store:    store,
		idp:      idp,
		provider: p,
		cookies:  map[string]string{},
	}
}

// passwordless makes an account without a password, as a first sign-in
// through a provider or LDAP does.
func (h *oidcHarness) passwordless(email, username string) User {
	h.t.Helper()
	u, err := h.store.Create(context.Background(), User{Email: email, Username: username, IsActive: true, Role: RoleUser})
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

// browser sends a request the way the browser would: with the cookies it
// holds for the path, keeping what Set-Cookie sends back.
func (h *oidcHarness) browser(method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.browserWith(h.cookies, method, path, body)
}

// browserWith is browser with another jar: another browser.
func (h *oidcHarness) browserWith(jar map[string]string, method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var buf bytes.Buffer
	if str, ok := body.(string); ok {
		buf.WriteString(str)
	} else if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(req.URL.Path, oidcCookiePath+"/") {
		for name, v := range jar {
			req.AddCookie(&http.Cookie{Name: name, Value: v})
		}
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(jar, c.Name)
		} else {
			jar[c.Name] = c.Value
		}
	}
	return rec
}

// callback runs start and the provider's sign-in, and returns the answer to
// the provider's redirect back to git2.
func (h *oidcHarness) callback(returnTo string, claims map[string]any) *httptest.ResponseRecorder {
	h.t.Helper()
	path := "/api/auth/oidc/company/start"
	if returnTo != "" {
		path += "?return_to=" + url.QueryEscape(returnTo)
	}
	start := h.browser(http.MethodGet, path, nil)
	if start.Code != http.StatusFound {
		h.t.Fatalf("start: status %d body %s", start.Code, start.Body)
	}
	code, state := h.idp.authorize(start.Header().Get("Location"), claims)
	return h.browser(http.MethodGet, callbackPath(code, state), nil)
}

func callbackPath(code, state string) string {
	return "/api/auth/oidc/company/callback?" + url.Values{"code": {code}, "state": {state}}.Encode()
}

// exchange posts the handoff code from the browser.
func (h *oidcHarness) exchange(code string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.browser(http.MethodPost, "/api/auth/oidc/exchange", map[string]string{"code": code})
}

// signIn runs the whole flow and returns the exchange answer.
func (h *oidcHarness) signIn(claims map[string]any) *httptest.ResponseRecorder {
	h.t.Helper()
	cb := h.callback("", claims)
	code := handoffCode(h.t, cb, "/sign-in/callback")
	return h.exchange(code)
}

// handoffCode checks that rec redirects to page with a code and returns it.
func handoffCode(t *testing.T, rec *httptest.ResponseRecorder, page string) string {
	t.Helper()
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusSeeOther || loc == nil || loc.Path != page || loc.Query().Get("code") == "" || len(loc.Query()) != 1 {
		t.Fatalf("callback: status %d, Location %q; want 303 to %s?code=… and nothing else", rec.Code, rec.Header().Get("Location"), page)
	}
	return loc.Query().Get("code")
}

// ssoError checks that rec sends the browser to page with ?sso_error=reason.
func ssoError(t *testing.T, rec *httptest.ResponseRecorder, page, reason string) {
	t.Helper()
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusSeeOther || loc == nil || loc.Path != page || loc.Query().Get("sso_error") != reason {
		t.Errorf("status %d, Location %q; want 303 to %s?sso_error=%s", rec.Code, rec.Header().Get("Location"), page, reason)
	}
}

func claimsFor(sub, email string, verified bool, username string) map[string]any {
	return map[string]any{"sub": sub, "email": email, "email_verified": verified, "preferred_username": username}
}

// ---- tests -------------------------------------------------------------------

func TestOIDCProvidersList(t *testing.T) {
	h := newOIDCHarness(t)
	h.store.providers = append(h.store.providers,
		OIDCProvider{ID: uuid.New(), Slug: "off", DisplayName: "Disabled", Enabled: false},
		OIDCProvider{ID: uuid.New(), Slug: "azure", DisplayName: "Azure AD", Enabled: true})
	rec := h.do(http.MethodGet, "/api/auth/oidc/providers", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var got struct{ Providers []SignInProvider }
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if len(got.Providers) != 2 || got.Providers[0].Slug != "azure" || got.Providers[1].Slug != "company" {
		t.Errorf("providers = %+v, want the enabled ones by display name", got.Providers)
	}
	if strings.Contains(rec.Body.String(), "issuer") || strings.Contains(rec.Body.String(), "client") {
		t.Errorf("sign-in list leaks provider settings: %s", rec.Body)
	}
}

// FR-22: the first sign-in creates the account; the next ones reuse it.
func TestOIDCFirstSignInCreatesTheAccount(t *testing.T) {
	h := newOIDCHarness(t)
	rec := h.signIn(claimsFor("sub-ada", "Ada@Example.com", true, "Ada.Lovelace"))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Access-Token") == "" || rec.Header().Get("X-Refresh-Token") == "" {
		t.Fatalf("exchange: status %d headers %v body %s", rec.Code, rec.Header(), rec.Body)
	}
	if strings.Contains(rec.Body.String(), rec.Header().Get("X-Access-Token")) {
		t.Error("token in the response body")
	}
	var body LoginResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.User.Email != "ada@example.com" || body.User.Username != "ada-lovelace" || body.User.Role != RoleUser {
		t.Errorf("created %+v", body.User)
	}

	// Signed in with the new tokens.
	if me := h.do(http.MethodGet, "/api/auth/me", rec.Header().Get("X-Access-Token"), nil); me.Code != http.StatusOK {
		t.Errorf("/me with the new token: status %d", me.Code)
	}
	// The account has no password: password sign-in is refused.
	if rec := h.do(http.MethodPost, "/api/auth/login", "", LoginRequest{Email: "ada@example.com", Password: "anything-at-all"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("password sign-in of an SSO-only account: status %d, want 401", rec.Code)
	}

	// Second sign-in: same account, none created.
	again := h.signIn(claimsFor("sub-ada", "ada@example.com", true, "someone-else"))
	var body2 LoginResponse
	_ = json.Unmarshal(again.Body.Bytes(), &body2)
	if again.Code != http.StatusOK || body2.User.ID != body.User.ID || len(h.store.users) != 1 {
		t.Errorf("second sign-in: status %d user %v, %d users", again.Code, body2.User.ID, len(h.store.users))
	}
}

// A verified email links an account without a password (made by another
// provider, or by LDAP).
func TestOIDCLinksAVerifiedEmail(t *testing.T) {
	h := newOIDCHarness(t)
	h.passwordless("grace@example.com", "grace")
	rec := h.signIn(claimsFor("sub-grace", "grace@example.com", true, ""))
	var body LoginResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusOK || body.User.Username != "grace" || len(h.store.users) != 1 {
		t.Fatalf("status %d user %+v, %d users; want the existing account", rec.Code, body.User, len(h.store.users))
	}
	if _, ok := h.store.identities[identityKey{h.provider.ID, "sub-grace"}]; !ok {
		t.Error("identity not linked")
	}
	// email_verified as the string "true", as some providers send it.
	h.passwordless("hopper@example.com", "hopper")
	claims := claimsFor("sub-hopper", "hopper@example.com", true, "")
	claims["email_verified"] = "true"
	if rec := h.signIn(claims); rec.Code != http.StatusOK {
		t.Errorf(`email_verified "true": status %d`, rec.Code)
	}
}

// #96: someone registers the victim's address with their own password
// before the victim's first sign-in. Linking would let them keep signing in
// to the account the victim then uses. An account with a password is never
// linked, even on a verified email.
func TestOIDCDoesNotLinkAnAccountWithAPassword(t *testing.T) {
	h := newOIDCHarness(t)
	h.register("grace@example.com", "grace") // the pre-registered account
	ssoError(t, h.callback("", claimsFor("sub-grace", "grace@example.com", true, "")), "/sign-in", ssoEmailInUse)
	if len(h.store.identities) != 0 || len(h.store.users) != 1 {
		t.Fatalf("linked or created: %d identities, %d users", len(h.store.identities), len(h.store.users))
	}
	// The password keeps working for whoever owns it.
	h.login("grace@example.com")
}

// An unverified email that matches an account is refused: linking on it
// would hand the account to whoever set that address at the provider.
func TestOIDCRefusesAnUnverifiedEmailThatIsTaken(t *testing.T) {
	h := newOIDCHarness(t)
	h.register("grace@example.com", "grace")
	ssoError(t, h.callback("", claimsFor("sub-x", "grace@example.com", false, "")), "/sign-in", ssoEmailInUse)
	if len(h.store.identities) != 0 {
		t.Error("identity linked on an unverified email")
	}
}

// An unverified email that no account has is refused too: the real owner,
// verified at another provider, would later be linked into an account
// someone else can still enter (#39 review).
func TestOIDCRefusesAnUnverifiedNewEmail(t *testing.T) {
	h := newOIDCHarness(t)
	ssoError(t, h.callback("", claimsFor("sub-x", "victim@example.com", false, "")), "/sign-in", ssoEmailUnverified)
	if len(h.store.users) != 0 || len(h.store.identities) != 0 {
		t.Error("account or identity created on an unverified email")
	}
}

// v0 never links an admin account by email (Ceyda's #39 review); an admin
// keeps signing in with a password.
func TestOIDCDoesNotLinkAnAdmin(t *testing.T) {
	h := newOIDCHarness(t)
	h.register("root@example.com", "root")
	h.store.mu.Lock()
	for id, u := range h.store.users {
		if u.Email == "root@example.com" {
			u.Role = RoleAdmin
			h.store.users[id] = u
		}
	}
	h.store.mu.Unlock()
	ssoError(t, h.callback("", claimsFor("sub-root", "root@example.com", true, "")), "/sign-in", ssoEmailInUse)
	if len(h.store.identities) != 0 {
		t.Error("identity linked to an admin account")
	}
}

// An account already linked to another sub at this provider is not linked
// again (email_in_use).
func TestOIDCOneIdentityPerProvider(t *testing.T) {
	h := newOIDCHarness(t)
	h.signIn(claimsFor("sub-1", "ada@example.com", true, "ada"))
	ssoError(t, h.callback("", claimsFor("sub-2", "ada@example.com", true, "ada")), "/sign-in", ssoEmailInUse)
}

// A provider changed or disabled by an admin in the middle of a sign-in
// links nothing (#40 review): its sub came from the old settings.
func TestOIDCProviderChangedDuringSignIn(t *testing.T) {
	for name, change := range map[string]func(*OIDCProvider){
		"disabled":      func(p *OIDCProvider) { p.Enabled = false },
		"new client id": func(p *OIDCProvider) { p.ClientID = "other" },
	} {
		h := newOIDCHarness(t)
		h.passwordless("grace@example.com", "grace")
		h.store.beforeLink = func() {
			h.store.mu.Lock()
			change(&h.store.providers[0])
			h.store.mu.Unlock()
		}
		ssoError(t, h.callback("", claimsFor("sub-new", "new@example.com", true, "")), "/sign-in", ssoFailed)
		h.store.mu.Lock()
		h.store.providers[0] = h.provider
		h.store.mu.Unlock()
		ssoError(t, h.callback("", claimsFor("sub-grace", "grace@example.com", true, "")), "/sign-in", ssoFailed)
		if len(h.store.identities) != 0 || len(h.store.users) != 1 {
			t.Errorf("%s: %d identities, %d users after refused sign-ins", name, len(h.store.identities), len(h.store.users))
		}
	}
}

// A reserved name (#29) is never a username: preferred_username "admin"
// falls back to the email (#41 review).
func TestOIDCSkipsReservedUsernames(t *testing.T) {
	h := newOIDCHarness(t)
	rec := h.signIn(claimsFor("sub-a", "ada@example.com", true, "admin"))
	var body LoginResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusOK || body.User.Username != "ada" {
		t.Errorf("status %d username %q, want ada", rec.Code, body.User.Username)
	}
	if got := usernameCandidates("sign-in", "api@example.com"); got[0] != "user" {
		t.Errorf("candidates from two reserved names start with %q, want user", got[0])
	}
}

func TestOIDCRefusesADisabledAccount(t *testing.T) {
	h := newOIDCHarness(t)
	h.signIn(claimsFor("sub-ada", "ada@example.com", true, "ada"))
	h.store.setActive("ada@example.com", false)
	ssoError(t, h.callback("", claimsFor("sub-ada", "ada@example.com", true, "ada")), "/sign-in", ssoAccountDisabled)
}

func TestOIDCPicksAFreeUsername(t *testing.T) {
	h := newOIDCHarness(t)
	h.register("ada@other.example", "ada")
	rec := h.signIn(claimsFor("sub-ada", "ada@example.com", true, "ada"))
	var body LoginResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.User.Username != "ada-2" {
		t.Errorf("username = %q, want ada-2", body.User.Username)
	}
	// No preferred_username: the part of the email before "@".
	rec = h.signIn(claimsFor("sub-bob", "bob.smith@example.com", true, ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.User.Username != "bob-smith" {
		t.Errorf("username = %q, want bob-smith", body.User.Username)
	}
}

// Everything the callback checks: a failed check never signs anyone in.
func TestOIDCCallbackChecks(t *testing.T) {
	ada := claimsFor("sub-ada", "ada@example.com", true, "ada")
	tests := []struct {
		name   string
		fault  func(*fakeIDP)
		reason string
	}{
		{"id token signed with another key", func(i *fakeIDP) { i.otherKey, _ = rsa.GenerateKey(rand.Reader, 2048) }, ssoFailed},
		{"wrong nonce", func(i *fakeIDP) { i.wrongNonce = true }, ssoFailed},
		{"wrong audience", func(i *fakeIDP) { i.wrongAud = true }, ssoFailed},
		{"no id token", func(i *fakeIDP) { i.noIDToken = true }, ssoFailed},
		{"provider refuses the code", func(i *fakeIDP) { i.tokenRefuses = true }, ssoFailed},
		{"provider down at callback", func(i *fakeIDP) { i.srv.Close() }, ssoProviderUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newOIDCHarness(t)
			start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
			code, state := h.idp.authorize(start.Header().Get("Location"), ada)
			tt.fault(h.idp)
			ssoError(t, h.browser(http.MethodGet, callbackPath(code, state), nil), "/sign-in", tt.reason)
			if len(h.store.users) != 0 {
				t.Error("an account was created")
			}
		})
	}
}

func TestOIDCStateWorksOnce(t *testing.T) {
	h := newOIDCHarness(t)
	start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
	ada := claimsFor("sub-ada", "ada@example.com", true, "ada")
	// Two valid codes for the same state: the provider would accept both,
	// so only git2's own state check can refuse the second.
	code1, state := h.idp.authorize(start.Header().Get("Location"), ada)
	code2, _ := h.idp.authorize(start.Header().Get("Location"), ada)
	handoffCode(t, h.browser(http.MethodGet, callbackPath(code1, state), nil), "/sign-in/callback")
	ssoError(t, h.browser(http.MethodGet, callbackPath(code2, state), nil), "/sign-in", ssoExpired)

	ssoError(t, h.browser(http.MethodGet, callbackPath("x", "forged"), nil), "/sign-in", ssoExpired)
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/callback?code=x", nil), "/sign-in", ssoFailed)

	// A state expires after 10 minutes.
	start = h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
	code3, state3 := h.idp.authorize(start.Header().Get("Location"), ada)
	h.mr.FastForward(oidcStateTTL + time.Second)
	ssoError(t, h.browser(http.MethodGet, callbackPath(code3, state3), nil), "/sign-in", ssoExpired)
}

// Login CSRF (#39, #41 review): a callback or handoff link only works in the
// browser that started the sign-in.
func TestOIDCBindsTheBrowser(t *testing.T) {
	ada := claimsFor("sub-ada", "ada@example.com", true, "ada")

	t.Run("the cookie", func(t *testing.T) {
		h := newOIDCHarness(t)
		start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
		var c *http.Cookie
		for _, k := range start.Result().Cookies() {
			if k.Name == oidcCookie {
				c = k
			}
		}
		if c == nil || c.Path != "/api/auth/oidc" || c.MaxAge != 600 || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || len(c.Value) != 43 {
			t.Fatalf("binding cookie = %+v", c)
		}
		// Only a hash is stored with the state.
		for _, k := range h.mr.Keys() {
			if v, _ := h.mr.Get(k); strings.Contains(v, c.Value) {
				t.Errorf("Redis key %s holds the cookie value", k)
			}
		}
	})

	t.Run("Secure follows GIT2_EXTERNAL_URL", func(t *testing.T) {
		h := newOIDCHarness(t)
		h.handler.deps.OIDC.ExternalURL, _ = url.Parse("http://localhost:5173")
		h.handler.deps.OIDC.HTTPClient = h.idp.srv.Client()
		start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
		for _, k := range start.Result().Cookies() {
			if k.Name == oidcCookie && k.Secure {
				t.Error("Secure cookie on an http instance")
			}
		}
	})

	t.Run("callback in another browser", func(t *testing.T) {
		for name, jar := range map[string]map[string]string{
			"no cookie":      {},
			"another cookie": {oidcCookie: randomToken()},
			"malformed":      {oidcCookie: "x"},
		} {
			h := newOIDCHarness(t)
			start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
			code, state := h.idp.authorize(start.Header().Get("Location"), ada)
			ssoError(t, h.browserWith(jar, http.MethodGet, callbackPath(code, state), nil), "/sign-in", ssoExpired)
			if len(h.store.users) != 0 {
				t.Errorf("%s: an account was created", name)
			}
			// The state is used up: the starting browser cannot finish either.
			ssoError(t, h.browser(http.MethodGet, callbackPath(code, state), nil), "/sign-in", ssoExpired)
		}
	})

	t.Run("handoff code in another browser", func(t *testing.T) {
		h := newOIDCHarness(t)
		code := handoffCode(t, h.callback("", ada), "/sign-in/callback")
		other := map[string]string{oidcCookie: randomToken()}
		if rec := h.browserWith(other, http.MethodPost, "/api/auth/oidc/exchange", map[string]string{"code": code}); rec.Code != http.StatusUnauthorized || rec.Header().Get("X-Access-Token") != "" {
			t.Errorf("exchange in another browser: status %d", rec.Code)
		}
		if rec := h.browserWith(map[string]string{}, http.MethodPost, "/api/auth/oidc/exchange", map[string]string{"code": code}); rec.Code != http.StatusUnauthorized {
			t.Errorf("exchange without the cookie: status %d", rec.Code)
		}
		// Used up by the first try.
		if rec := h.exchange(code); rec.Code != http.StatusUnauthorized {
			t.Errorf("exchange after a refused try: status %d, want 401", rec.Code)
		}
	})

	t.Run("two tabs", func(t *testing.T) {
		h := newOIDCHarness(t)
		startA := h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to=%2Fa", nil)
		first := h.cookies[oidcCookie]
		h.mr.FastForward(9 * time.Minute)
		startB := h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to=%2Fb", nil)
		if h.cookies[oidcCookie] != first {
			t.Fatal("the second tab replaced the cookie")
		}
		if !strings.Contains(startB.Header().Get("Set-Cookie"), "Max-Age=600") {
			t.Errorf("reused cookie not sent again with a fresh Max-Age: %q", startB.Header().Get("Set-Cookie"))
		}
		codeA, stateA := h.idp.authorize(startA.Header().Get("Location"), ada)
		codeB, stateB := h.idp.authorize(startB.Header().Get("Location"), ada)
		for _, tab := range []struct{ code, state, want string }{{codeA, stateA, "/a"}, {codeB, stateB, "/b"}} {
			rec := h.exchange(handoffCode(t, h.browser(http.MethodGet, callbackPath(tab.code, tab.state), nil), "/sign-in/callback"))
			var body OIDCExchangeResponse
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != http.StatusOK || body.ReturnTo != tab.want {
				t.Errorf("tab %s: status %d return_to %q", tab.want, rec.Code, body.ReturnTo)
			}
		}
	})
}

func TestOIDCUserCancelled(t *testing.T) {
	h := newOIDCHarness(t)
	start := h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to=%2Fadmin%2Fusers", nil)
	_, state := h.idp.authorize(start.Header().Get("Location"), nil)
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/callback?error=access_denied&state="+state, nil), "/admin/sign-in", ssoCancelled)
}

// return_to travels with the state and the handoff code, never in the
// callback's URL; /exchange returns it (#39 review).
func TestOIDCReturnTo(t *testing.T) {
	h := newOIDCHarness(t)
	// A path under /admin/ comes back through Admin's callback page.
	cb := h.callback("/admin/users?page=2", claimsFor("sub-ada", "ada@example.com", true, "ada"))
	code := handoffCode(t, cb, "/admin/sign-in/callback")
	if loc, _ := url.Parse(cb.Header().Get("Location")); loc.Host != "" || strings.Contains(loc.RawQuery, "return_to") {
		t.Errorf("callback redirect = %q", cb.Header().Get("Location"))
	}
	rec := h.exchange(code)
	var body OIDCExchangeResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusOK || body.ReturnTo != "/admin/users?page=2" || body.User.Username != "ada" {
		t.Errorf("exchange: status %d body %s", rec.Code, rec.Body)
	}
	// Without return_to, "/".
	rec = h.signIn(claimsFor("sub-ada", "ada@example.com", true, "ada"))
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.ReturnTo != "/" {
		t.Errorf("default return_to = %q", body.ReturnTo)
	}

	for _, bad := range []string{"https://evil.example", "//evil.example", `/\evil.example`, "relative", "/x\ny"} {
		if rec := h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to="+url.QueryEscape(bad), nil); rec.Code != http.StatusBadRequest {
			t.Errorf("return_to %q: status %d, want 400", bad, rec.Code)
		}
	}
}

func TestOIDCStartErrors(t *testing.T) {
	h := newOIDCHarness(t)
	// A browser navigation never ends on a JSON error (#92 review).
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/nope/start", nil), "/sign-in", ssoFailed)
	h.store.providers[0].Enabled = false
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to=%2Fadmin%2Fusers", nil), "/admin/sign-in", ssoFailed)
	h.store.providers[0].Enabled = true

	// A database fault is not "no such provider": never a 404 (#41 review).
	h.store.findFail = errors.New("connection refused")
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/start?return_to=%2Fadmin%2F", nil), "/admin/sign-in", ssoFailed)
	h.store.findFail = nil

	h.idp.srv.Close()
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil), "/sign-in", ssoProviderUnavailable)
}

// Ceyda's #39 review: the https rule holds for every discovery document read
// at sign-in, not only when the provider was saved.
func TestOIDCDiscoveryAtSignInMustBeHTTPS(t *testing.T) {
	h := newOIDCHarness(t)
	h.idp.httpJWKS = true
	ssoError(t, h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil), "/sign-in", ssoProviderUnavailable)
}

// The discovery document is reused for a few minutes, not fetched on every
// start and callback (#41 review).
func TestOIDCCachesDiscovery(t *testing.T) {
	h := newOIDCHarness(t)
	h.signIn(claimsFor("sub-ada", "ada@example.com", true, "ada"))
	h.signIn(claimsFor("sub-ada", "ada@example.com", true, "ada"))
	if h.idp.discoveries != 1 {
		t.Errorf("discovery fetched %d times for two sign-ins, want 1", h.idp.discoveries)
	}
}

// A slow provider ends in provider_unavailable within the deadline, not in
// a gateway timeout (Ceyda's #39 review).
func TestOIDCSlowProvider(t *testing.T) {
	h := newOIDCHarness(t)
	h.handler.oidcDeadline = 300 * time.Millisecond
	start := h.browser(http.MethodGet, "/api/auth/oidc/company/start", nil)
	code, state := h.idp.authorize(start.Header().Get("Location"), claimsFor("sub-ada", "ada@example.com", true, "ada"))
	h.idp.tokenDelay = 5 * time.Second
	began := time.Now()
	ssoError(t, h.browser(http.MethodGet, callbackPath(code, state), nil), "/sign-in", ssoProviderUnavailable)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("callback took %v with a 300 ms deadline", took)
	}
}

func TestOIDCExchangeCodeWorksOnce(t *testing.T) {
	h := newOIDCHarness(t)
	code := handoffCode(t, h.callback("", claimsFor("sub-ada", "ada@example.com", true, "ada")), "/sign-in/callback")
	if rec := h.exchange(code); rec.Code != http.StatusOK {
		t.Fatalf("first exchange: status %d", rec.Code)
	}
	if rec := h.exchange(code); rec.Code != http.StatusUnauthorized {
		t.Errorf("second exchange: status %d, want 401", rec.Code)
	}

	code = handoffCode(t, h.callback("", claimsFor("sub-ada", "ada@example.com", true, "ada")), "/sign-in/callback")
	h.mr.FastForward(oidcHandoffTTL + time.Second)
	if rec := h.exchange(code); rec.Code != http.StatusUnauthorized {
		t.Errorf("expired code: status %d, want 401", rec.Code)
	}

	// Disabled between the callback and the exchange.
	code = handoffCode(t, h.callback("", claimsFor("sub-ada", "ada@example.com", true, "ada")), "/sign-in/callback")
	h.store.setActive("ada@example.com", false)
	if rec := h.exchange(code); rec.Code != http.StatusUnauthorized {
		t.Errorf("disabled meanwhile: status %d, want 401", rec.Code)
	}

	if rec := h.browser(http.MethodPost, "/api/auth/oidc/exchange", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("no code: status %d, want 400", rec.Code)
	}
}

func TestOIDCOff(t *testing.T) {
	h := newOIDCHarness(t)
	_ = h // the provider exists, but without a key or URL OIDC is off:
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	hd, _ := NewHandler(Deps{Users: h.store, Providers: h.store, OIDC: OIDCSettings{}, JWT: h.jwt, Redis: rdb})
	r := chi.NewRouter()
	r.Route("/api", hd.Mount)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/providers", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"providers":[]`) {
		t.Errorf("providers: status %d body %s", rec.Code, rec.Body)
	}

	// Start goes back to the sign-in page of the plane it came from, with
	// the reason, and begins no flow (#97 review).
	for path, wantLoc := range map[string]string{
		"/api/auth/oidc/company/start":                            "/sign-in?sso_error=failed",
		"/api/auth/oidc/company/start?return_to=%2Fadmin%2Fusers": "/admin/sign-in?sso_error=failed",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != wantLoc {
			t.Errorf("%s: status %d Location %q, want 303 %q", path, rec.Code, rec.Header().Get("Location"), wantLoc)
		}
	}
	for _, k := range mr.Keys() {
		if strings.HasPrefix(k, oidcStatePrefix) {
			t.Errorf("OIDC off began a flow: %s", k)
		}
	}
}

func TestUsernameCandidates(t *testing.T) {
	got := usernameCandidates("Ada.Lovelace", "ada@example.com")
	if len(got) < 4 || got[0] != "ada-lovelace" || got[1] != "ada" || got[2] != "ada-lovelace-2" || got[3] != "ada-2" {
		t.Errorf("first candidates = %v", got[:min(len(got), 4)])
	}
	// Nothing usable from the provider: "user", then "user-2".
	if got := usernameCandidates("", "@example.com"); len(got) < 2 || got[0] != "user" || got[1] != "user-2" {
		t.Errorf("fallback candidates = %v", got[:min(len(got), 2)])
	}
	for _, c := range got {
		if validateUsername(c) != nil {
			t.Errorf("invalid candidate %q", c)
		}
	}
	long := usernameCandidates(strings.Repeat("a", 60), "x@example.com")
	for _, c := range long {
		if len(c) > 39 {
			t.Errorf("candidate %q is longer than 39", c)
		}
	}
	for in, want := range map[string]string{"--Ada__": "ada__", "é.x.y": "x-y", "ab": "", "  Bob Smith ": "bob-smith"} {
		if got := cleanUsername(in); got != want {
			t.Errorf("cleanUsername(%q) = %q, want %q", in, got, want)
		}
	}
}
