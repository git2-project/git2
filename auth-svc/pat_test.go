package authsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// memPATs is an in-memory PATManager with PostgresStore's rules: it reads the
// account from memStore, so disabling a user there stops their tokens.
type memPATs struct {
	mu      sync.Mutex
	users   *memStore
	tokens  map[uuid.UUID]memPAT
	fail    error
	touched int
}

type memPAT struct {
	PAT
	hash string
}

func newMemPATs(users *memStore) *memPATs {
	return &memPATs{users: users, tokens: map[uuid.UUID]memPAT{}}
}

func (m *memPATs) CreatePAT(_ context.Context, p NewPAT) (PAT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return PAT{}, m.fail
	}
	n := 0
	for _, t := range m.tokens {
		if t.UserID == p.UserID && t.Name == p.Name {
			return PAT{}, ErrPATNameTaken
		}
		if t.UserID == p.UserID {
			n++
		}
	}
	if n >= MaxPATsPerUser {
		return PAT{}, ErrPATLimit
	}
	id, _ := uuid.NewV7()
	created := PAT{ID: id, UserID: p.UserID, Name: p.Name, Prefix: p.Prefix, Scopes: p.Scopes, ExpiresAt: p.ExpiresAt, CreatedAt: time.Now()}
	m.tokens[id] = memPAT{PAT: created, hash: string(p.Hash)}
	return created, nil
}

func (m *memPATs) ListPATs(_ context.Context, userID uuid.UUID) ([]PAT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	out := []PAT{}
	for _, t := range m.tokens {
		if t.UserID == userID {
			out = append(out, t.PAT)
		}
	}
	slices.SortFunc(out, func(a, b PAT) int { return strings.Compare(b.ID.String(), a.ID.String()) })
	return out, nil
}

func (m *memPATs) DeletePAT(_ context.Context, userID, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	if t, ok := m.tokens[id]; !ok || t.UserID != userID {
		return ErrPATNotFound
	}
	delete(m.tokens, id)
	return nil
}

func (m *memPATs) FindUsablePAT(ctx context.Context, hash []byte) (PAT, User, error) {
	m.mu.Lock()
	if m.fail != nil {
		m.mu.Unlock()
		return PAT{}, User{}, m.fail
	}
	var found *memPAT
	for _, t := range m.tokens {
		if t.hash == string(hash) {
			found = &t
			break
		}
	}
	m.mu.Unlock()
	if found == nil || (found.ExpiresAt != nil && !found.ExpiresAt.After(time.Now())) {
		return PAT{}, User{}, ErrPATNotFound
	}
	u, err := m.users.FindByID(ctx, found.UserID)
	if errors.Is(err, ErrNotFound) {
		return PAT{}, User{}, ErrPATNotFound
	}
	if err != nil {
		return PAT{}, User{}, err
	}
	if !u.IsActive || (u.TokensValidAfter != nil && !found.CreatedAt.After(*u.TokensValidAfter)) {
		return PAT{}, User{}, ErrPATNotFound
	}
	return found.PAT, u, nil
}

func (m *memPATs) TouchPAT(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.touched++
	if t, ok := m.tokens[id]; ok {
		now := time.Now()
		t.LastUsedAt = &now
		m.tokens[id] = t
	}
	return nil
}

func (m *memPATs) setFail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

// patHarness is the handler with PATs, and one signed-in user, ada.
type patHarness struct {
	*harness
	pats    *memPATs
	session string
}

func newPATHarness(t *testing.T) *patHarness {
	t.Helper()
	var pats *memPATs
	h := newHarnessWith(t, func(d *Deps, store *memStore) {
		pats = newMemPATs(store)
		d.PATs = pats
	})
	h.register("ada@example.com", "ada")
	access, _ := h.login("ada@example.com")
	return &patHarness{harness: h, pats: pats, session: access}
}

// create makes a token with the session and returns its value and record.
func (h *patHarness) create(name string, scopes ...Scope) (string, PATResponse) {
	h.t.Helper()
	rec := h.do(http.MethodPost, "/api/auth/tokens", h.session, CreatePATRequest{Name: name, Scopes: scopes})
	if rec.Code != http.StatusCreated {
		h.t.Fatalf("create token: status %d body %s", rec.Code, rec.Body)
	}
	var got PATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		h.t.Fatal(err)
	}
	return rec.Header().Get(headerPAT), got
}

func TestGeneratePAT(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		tok, err := generatePAT()
		if err != nil {
			t.Fatal(err)
		}
		if !IsPAT(tok) {
			t.Fatalf("%q does not look like a PAT", tok)
		}
		if seen[tok] {
			t.Fatalf("token %q came twice", tok)
		}
		seen[tok] = true
	}
}

func TestIsPAT(t *testing.T) {
	ok := "git2_pat_" + strings.Repeat("aZ09", 10)
	for s, want := range map[string]bool{
		ok:                                    true,
		ok[:len(ok)-1]:                        false, // too short
		ok + "a":                              false, // too long
		"git2_pat_" + strings.Repeat("-", 40): false,
		"ghp_" + strings.Repeat("a", 40):      false,
		"eyJhbGciOiJIUzI1NiJ9.e30.x":          false, // a JWT
		"":                                    false,
	} {
		if got := IsPAT(s); got != want {
			t.Errorf("IsPAT(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestNormalizeScopes(t *testing.T) {
	cases := []struct {
		in      []Scope
		want    []Scope
		wantErr bool
	}{
		{in: []Scope{"read"}, want: []Scope{"read"}},
		{in: []Scope{"write"}, want: []Scope{"read", "write"}},
		{in: []Scope{"write", "read", "write"}, want: []Scope{"read", "write"}},
		{in: nil, wantErr: true},
		{in: []Scope{}, wantErr: true},
		{in: []Scope{"admin"}, wantErr: true},
		{in: []Scope{"read", "Write"}, wantErr: true},
	}
	for _, c := range cases {
		got, err := normalizeScopes(c.in)
		if (err != nil) != c.wantErr || !slices.Equal(got, c.want) {
			t.Errorf("normalizeScopes(%v) = %v, %v; want %v, error %v", c.in, got, err, c.want, c.wantErr)
		}
	}
}

// FR-17: the value is shown once, in a header, and only its hash is stored.
func TestCreatePAT(t *testing.T) {
	h := newPATHarness(t)
	rec := h.do(http.MethodPost, "/api/auth/tokens", h.session, CreatePATRequest{Name: "  laptop  ", Scopes: []Scope{ScopeWrite}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	token := rec.Header().Get(headerPAT)
	if !IsPAT(token) {
		t.Fatalf("%s = %q, want a new token", headerPAT, token)
	}
	if strings.Contains(rec.Body.String(), token[len(patPrefix):]) {
		t.Fatalf("the token is in the body: %s", rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	var got PATResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "laptop" || !slices.Equal(got.Scopes, []Scope{ScopeRead, ScopeWrite}) || got.TokenPrefix != token[:patShownLen] {
		t.Errorf("token = %+v, want name laptop, scopes read and write, prefix %q", got, token[:patShownLen])
	}
	stored := h.pats.tokens[got.ID]
	if stored.hash != string(HashPAT(token)) {
		t.Error("the stored hash is not the token's SHA-256")
	}

	// The value is never shown again.
	list := h.do(http.MethodGet, "/api/auth/tokens", h.session, nil)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), token[len(patPrefix):]) {
		t.Fatalf("list: status %d, body %s", list.Code, list.Body)
	}
	if list.Header().Get(headerPAT) != "" {
		t.Fatal("the list answer carries a token header")
	}

	past := time.Now().Add(-time.Minute)
	for name, body := range map[string]any{
		"same name":          CreatePATRequest{Name: "laptop", Scopes: []Scope{ScopeRead}},
		"no name":            CreatePATRequest{Name: "  ", Scopes: []Scope{ScopeRead}},
		"long name":          CreatePATRequest{Name: strings.Repeat("ü", 101), Scopes: []Scope{ScopeRead}},
		"control in name":    CreatePATRequest{Name: "a\nb", Scopes: []Scope{ScopeRead}},
		"no scopes":          CreatePATRequest{Name: "ci"},
		"unknown scope":      CreatePATRequest{Name: "ci", Scopes: []Scope{"admin"}},
		"expiry in the past": CreatePATRequest{Name: "ci", Scopes: []Scope{ScopeRead}, ExpiresAt: &past},
		"unknown field":      `{"name":"ci","scopes":["read"],"user_id":"x"}`,
	} {
		rec := h.do(http.MethodPost, "/api/auth/tokens", h.session, body)
		want := http.StatusBadRequest
		if name == "same name" {
			want = http.StatusConflict
		}
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d: %s", name, rec.Code, want, rec.Body)
		}
	}
}

func TestListAndRevokePATs(t *testing.T) {
	h := newPATHarness(t)
	token, first := h.create("first", ScopeRead)
	_, second := h.create("second", ScopeWrite)

	var list PATListResponse
	rec := h.do(http.MethodGet, "/api/auth/tokens", h.session, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list: status %d, %v", rec.Code, err)
	}
	if len(list.Tokens) != 2 || list.Tokens[0].ID != second.ID || list.Tokens[1].ID != first.ID {
		t.Fatalf("list = %+v, want second then first", list.Tokens)
	}

	// Another user sees none of ada's tokens and cannot revoke them.
	h.register("bob@example.com", "bob")
	bob, _ := h.login("bob@example.com")
	rec = h.do(http.MethodGet, "/api/auth/tokens", bob, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Tokens) != 0 {
		t.Fatalf("bob's list: %s", rec.Body)
	}
	if rec := h.do(http.MethodDelete, "/api/auth/tokens/"+first.ID.String(), bob, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob revokes ada's token: status %d, want 404", rec.Code)
	}

	// FR-18: a revoked token is refused on the next request.
	if rec := h.do(http.MethodGet, "/api/auth/me", token, nil); rec.Code != http.StatusOK {
		t.Fatalf("me before revoking: status %d", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/auth/tokens/"+first.ID.String(), h.session, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: status %d body %s", rec.Code, rec.Body)
	}
	if rec := h.do(http.MethodGet, "/api/auth/me", token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("me after revoking: status %d, want 401", rec.Code)
	}
	for _, path := range []string{"/api/auth/tokens/" + first.ID.String(), "/api/auth/tokens/not-a-uuid"} {
		if rec := h.do(http.MethodDelete, path, h.session, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("DELETE %s: status %d, want 404", path, rec.Code)
		}
	}
}

// A leaked token cannot manage tokens: those routes need a session, and the
// refusal is a 403 so the client keeps its token.
func TestTokenRoutesRefusePATs(t *testing.T) {
	h := newPATHarness(t)
	token, rec := h.create("cli", ScopeWrite)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/auth/tokens"},
		{http.MethodPost, "/api/auth/tokens"},
		{http.MethodDelete, "/api/auth/tokens/" + rec.ID.String()},
	} {
		got := h.do(c.method, c.path, token, CreatePATRequest{Name: "more", Scopes: []Scope{ScopeWrite}})
		if got.Code != http.StatusForbidden {
			t.Errorf("%s %s with a PAT: status %d, want 403", c.method, c.path, got.Code)
		}
	}
	if len(h.pats.tokens) != 1 {
		t.Fatalf("%d tokens, want 1: a PAT made or revoked a token", len(h.pats.tokens))
	}
	if got := h.do(http.MethodGet, "/api/auth/tokens", "", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("no credentials: status %d, want 401", got.Code)
	}
}

// The CLI checks its token with /me (FR-83).
func TestMeWithPAT(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeRead)
	rec := h.do(http.MethodGet, "/api/auth/me", token, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"ada"`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	if h.pats.touched == 0 {
		t.Error("the use was not recorded")
	}
}

// FR-14: a disabled user's PATs stop working, and enabling the account again
// does not bring back tokens made before.
func TestPATOfDisabledUser(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeRead)
	ada, _ := h.store.FindByEmail(context.Background(), "ada@example.com")

	if _, err := h.store.Disable(context.Background(), ada.ID); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodGet, "/api/auth/me", token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled: status %d, want 401", rec.Code)
	}
	if err := h.store.Enable(context.Background(), ada.ID); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodGet, "/api/auth/me", token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("enabled again: status %d, want 401 for a token made before the disable", rec.Code)
	}
}

func TestExpiredPAT(t *testing.T) {
	h := newPATHarness(t)
	token, rec := h.create("short", ScopeRead)
	past := time.Now().Add(-time.Second)
	t1 := h.pats.tokens[rec.ID]
	t1.ExpiresAt = &past
	h.pats.tokens[rec.ID] = t1
	if got := h.do(http.MethodGet, "/api/auth/me", token, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", got.Code)
	}
}

// requireAuthServer runs RequireAuth with PATs in front of a handler that
// reports the caller.
func requireAuthServer(h *patHarness, opts ...AuthOption) http.Handler {
	return RequireAuth(h.jwt, h.redis, opts...)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scopes, viaPAT := TokenScopes(r.Context())
		_ = json.NewEncoder(w).Encode(map[string]any{"user": UserID(r.Context()), "pat": viaPAT, "scopes": scopes})
	}))
}

func call(t *testing.T, h http.Handler, method, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// FR-17: a read-only token never writes, whatever the route.
func TestRequireAuthAppliesPATScopes(t *testing.T) {
	h := newPATHarness(t)
	read, _ := h.create("read", ScopeRead)
	write, _ := h.create("write", ScopeWrite)
	srv := requireAuthServer(h, AcceptPATs(h.pats))

	for _, c := range []struct {
		token, method string
		want          int
	}{
		{read, http.MethodGet, http.StatusOK},
		{read, http.MethodHead, http.StatusOK},
		{read, http.MethodOptions, http.StatusForbidden}, // GET and HEAD only
		{read, http.MethodPost, http.StatusForbidden},
		{read, http.MethodPut, http.StatusForbidden},
		{read, http.MethodPatch, http.StatusForbidden},
		{read, http.MethodDelete, http.StatusForbidden},
		{write, http.MethodPost, http.StatusOK},
		{write, http.MethodDelete, http.StatusOK},
		{"git2_pat_" + strings.Repeat("0", 40), http.MethodGet, http.StatusUnauthorized},
	} {
		if rec := call(t, srv, c.method, c.token); rec.Code != c.want {
			t.Errorf("%s with %s: status %d, want %d", c.method, c.token[:patShownLen], rec.Code, c.want)
		}
	}

	rec := call(t, srv, http.MethodGet, read)
	var got struct {
		User   uuid.UUID `json:"user"`
		PAT    bool      `json:"pat"`
		Scopes []Scope   `json:"scopes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	ada, _ := h.store.FindByEmail(context.Background(), "ada@example.com")
	if got.User != ada.ID || !got.PAT || !slices.Equal(got.Scopes, []Scope{ScopeRead}) {
		t.Fatalf("caller = %+v, want ada through a read token", got)
	}
	rec = call(t, srv, http.MethodPost, h.session)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got.PAT || got.Scopes != nil {
		t.Fatalf("session: status %d, caller %+v, want no scopes", rec.Code, got)
	}
}

// A database fault is a 503, never a 401: clients drop their tokens on a 401.
func TestRequireAuthPATStoreFault(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeRead)
	h.pats.setFail(errors.New("connection refused"))
	if rec := call(t, requireAuthServer(h, AcceptPATs(h.pats)), http.MethodGet, token); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", rec.Code)
	}
}

func TestRequireAuthWithoutPATsAnswers403(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeWrite)
	if rec := call(t, requireAuthServer(h), http.MethodGet, token); rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
}

// Ceyda's #63 review: a token used again within a minute costs no write.
func TestPATTouchedAtMostOnceAMinute(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeRead)
	srv := requireAuthServer(h, AcceptPATs(h.pats))
	for range 3 {
		if rec := call(t, srv, http.MethodGet, token); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
	}
	if h.pats.touched != 1 {
		t.Errorf("touched %d times for three uses within a minute, want 1", h.pats.touched)
	}
}

// Ceyda's #63 review: made-up tokens from one IP are cut off after
// patFailLimit, so they cannot keep the database busy. The limit fails open.
func TestPATFailureLimit(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("cli", ScopeRead)
	srv := requireAuthServer(h, AcceptPATs(h.pats))
	fake := func(i int) string { return fmt.Sprintf("git2_pat_%040d", i) }
	for i := range patFailLimit {
		if rec := call(t, srv, http.MethodGet, fake(i)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("fake token %d: status %d, want 401", i, rec.Code)
		}
	}
	rec := call(t, srv, http.MethodGet, fake(999))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("over the limit: status %d Retry-After %q, want 429 and 60", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Sessions are not affected.
	if rec := call(t, srv, http.MethodGet, h.session); rec.Code != http.StatusOK {
		t.Errorf("session after the PAT limit: status %d", rec.Code)
	}
	// The window ends.
	h.mr.FastForward(patFailWindow + time.Second)
	if rec := call(t, srv, http.MethodGet, token); rec.Code != http.StatusOK {
		t.Errorf("real token after the window: status %d", rec.Code)
	}
	// Redis down: the limit lets requests through.
	h.mr.Close()
	if rec := call(t, srv, http.MethodGet, fake(1000)); rec.Code != http.StatusUnauthorized {
		t.Errorf("with Redis down: status %d, want 401", rec.Code)
	}
}

func TestPATCapPerUser(t *testing.T) {
	h := newPATHarness(t)
	for i := range MaxPATsPerUser {
		h.create(fmt.Sprintf("t%d", i), ScopeRead)
	}
	rec := h.do(http.MethodPost, "/api/auth/tokens", h.session, CreatePATRequest{Name: "one more", Scopes: []Scope{ScopeRead}})
	if rec.Code != http.StatusConflict || rec.Header().Get(headerPAT) != "" {
		t.Fatalf("token over the cap: status %d, want 409 without a token", rec.Code)
	}
}
