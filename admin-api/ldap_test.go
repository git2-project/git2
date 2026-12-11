package adminapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/ldaptest"
	"github.com/google/uuid"
)

// The memStore's LDAPStore side, with the rules of 011_auth_ldap.sql: one
// settings row, a nil sealed password keeps the stored one, mappings unique
// per (group, team) and deleted with their team.

func (s *memStore) GetLDAPSettings(context.Context) (authsvc.LDAPSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return authsvc.LDAPSettings{}, err
	}
	if s.ldap == nil {
		return authsvc.LDAPSettings{}, authsvc.ErrLDAPNotConfigured
	}
	return *s.ldap, nil
}

func (s *memStore) PutLDAPSettings(_ context.Context, in authsvc.LDAPSettings) (authsvc.LDAPSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return authsvc.LDAPSettings{}, err
	}
	if s.ldap != nil && s.ldapLinked && in.IDAttribute != s.ldap.IDAttribute {
		return authsvc.LDAPSettings{}, authsvc.ErrLDAPIDAttributeLocked
	}
	now := time.Now()
	in.CreatedAt, in.UpdatedAt = now, now
	if s.ldap != nil {
		in.CreatedAt = s.ldap.CreatedAt
		if in.SealedBindPassword == nil {
			in.SealedBindPassword = s.ldap.SealedBindPassword
		}
	}
	s.ldap = &in
	return in, nil
}

func (s *memStore) DeleteLDAPSettings(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return err
	}
	if s.ldap == nil {
		return authsvc.ErrLDAPNotConfigured
	}
	s.ldap = nil
	return nil
}

func (s *memStore) ListLDAPGroupMappings(context.Context) ([]authsvc.LDAPGroupMapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return nil, err
	}
	var out []authsvc.LDAPGroupMapping
	for _, m := range s.mappings {
		if i := s.teamIndex(m.TeamID); i >= 0 { // deleted with their team
			m.TeamName = s.teams[i].Name
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *memStore) CreateLDAPGroupMapping(_ context.Context, m authsvc.LDAPGroupMapping) (authsvc.LDAPGroupMapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return authsvc.LDAPGroupMapping{}, err
	}
	i := s.teamIndex(m.TeamID)
	if i < 0 {
		return authsvc.LDAPGroupMapping{}, authsvc.ErrTeamNotFound
	}
	if slices.ContainsFunc(s.mappings, func(o authsvc.LDAPGroupMapping) bool { return o.GroupDN == m.GroupDN && o.TeamID == m.TeamID }) {
		return authsvc.LDAPGroupMapping{}, authsvc.ErrMappingExists
	}
	m.ID, m.TeamName, m.CreatedAt = uuid.New(), s.teams[i].Name, time.Now()
	s.mappings = append(s.mappings, m)
	return m, nil
}

func (s *memStore) DeleteLDAPGroupMapping(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.teamFailure(); err != nil {
		return err
	}
	i := slices.IndexFunc(s.mappings, func(m authsvc.LDAPGroupMapping) bool { return m.ID == id })
	if i < 0 {
		return authsvc.ErrMappingNotFound
	}
	s.mappings = slices.Delete(s.mappings, i, i+1)
	return nil
}

const (
	testServiceDN = "cn=git2,ou=services,dc=example,dc=org"
	testServicePW = "service-secret"
)

// testDirectory runs a directory with a service account, a person and a
// group.
func testDirectory(t *testing.T) *ldaptest.Server {
	t.Helper()
	return ldaptest.New(t, testServiceDN,
		ldaptest.Entry{DN: testServiceDN, Password: testServicePW, Attrs: map[string][]string{"objectClass": {"applicationProcess"}}},
		ldaptest.Entry{DN: "uid=ada,ou=people,dc=example,dc=org", Password: "ada-pass",
			Attrs: map[string][]string{"objectClass": {"person"}, "uid": {"ada"}}},
		ldaptest.Entry{DN: "cn=devs,ou=groups,dc=example,dc=org",
			Attrs: map[string][]string{"objectClass": {"groupOfNames"}, "member": {"uid=ada,ou=people,dc=example,dc=org"}}},
	)
}

func ldapBody(url string) map[string]any {
	return map[string]any{
		"url": url, "bind_dn": testServiceDN, "bind_password": testServicePW,
		"user_base_dn": "ou=people,dc=example,dc=org", "group_base_dn": "ou=groups,dc=example,dc=org",
	}
}

func TestLDAPRoutesNeedAnAdmin(t *testing.T) {
	h := newHarness(t)
	user := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	tok := h.token(user.ID)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/ldap"},
		{http.MethodPut, "/api/admin/ldap"},
		{http.MethodDelete, "/api/admin/ldap"},
		{http.MethodGet, "/api/admin/ldap/group-mappings"},
		{http.MethodPost, "/api/admin/ldap/group-mappings"},
		{http.MethodDelete, "/api/admin/ldap/group-mappings/" + uuid.NewString()},
	} {
		if rec := h.do(c.method, c.path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: %d", c.method, c.path, rec.Code)
		}
		if rec := h.do(c.method, c.path, tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d", c.method, c.path, rec.Code)
		}
	}
}

func TestPutLDAPSettings(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)

	if rec := h.do(http.MethodGet, "/api/admin/ldap", h.adminToken, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get before put: %d", rec.Code)
	}

	rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL))
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), testServicePW) || strings.Contains(rec.Body.String(), `"bind_password"`) {
		t.Fatalf("the bind password came back: %s", rec.Body)
	}
	got := decode[LDAPSettings](t, rec)
	if !got.HasBindPassword || !got.Enabled || got.UsernameAttribute != "uid" || got.IDAttribute != "entryUUID" ||
		got.UserFilter != authsvc.DefaultLDAPUserFilter || got.GroupMemberAttribute != "member" {
		t.Fatalf("settings = %+v", got)
	}
	// Stored sealed, and it opens to what was sent.
	ldapDir := authsvc.LDAPDirectory{Box: h.oidc.Box}
	if pw, err := ldapDir.BindPassword(*h.store.ldap); err != nil || pw != testServicePW {
		t.Fatalf("stored password: %q, %v", pw, err)
	}
	if string(h.store.ldap.SealedBindPassword) == testServicePW {
		t.Fatal("stored in clear")
	}
	if rec := h.do(http.MethodGet, "/api/admin/ldap", h.adminToken, nil); rec.Code != http.StatusOK || decode[LDAPSettings](t, rec).URL != dir.URL {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}

	// Without bind_password the stored one is kept (same connection).
	// Disabling runs no check.
	body := ldapBody(dir.URL)
	delete(body, "bind_password")
	body["enabled"] = false
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, body); rec.Code != http.StatusOK || decode[LDAPSettings](t, rec).Enabled {
		t.Fatalf("put without password: %d %s", rec.Code, rec.Body)
	}
	if pw, _ := ldapDir.BindPassword(*h.store.ldap); pw != testServicePW {
		t.Fatal("the stored password changed")
	}

	if rec := h.do(http.MethodDelete, "/api/admin/ldap", h.adminToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/admin/ldap", h.adminToken, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again: %d", rec.Code)
	}
	// With nothing stored, the password is required.
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, body); rec.Code != http.StatusBadRequest || !strings.Contains(errorOf(t, rec), "bind_password is required") {
		t.Fatalf("put without password, none stored: %d %s", rec.Code, rec.Body)
	}
}

// UC-05 E2: settings that do not work are not saved.
func TestPutLDAPSettingsChecksTheDirectory(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL)); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	saved := *h.store.ldap

	for name, edit := range map[string]func(map[string]any){
		"wrong bind password": func(b map[string]any) { b["bind_password"] = "wrong" },
		"missing user base":   func(b map[string]any) { b["user_base_dn"] = "ou=nobody,dc=example,dc=org" },
		"missing group base":  func(b map[string]any) { b["group_base_dn"] = "ou=nogroups,dc=example,dc=org" },
		"unreachable":         func(b map[string]any) { b["url"] = "ldap://127.0.0.1:1" },
	} {
		b := ldapBody(dir.URL)
		edit(b)
		rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b)
		if rec.Code != http.StatusBadRequest || !strings.Contains(errorOf(t, rec), "LDAP check failed") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if h.store.ldap.URL != saved.URL || h.store.ldap.UserBaseDN != saved.UserBaseDN || h.store.ldap.GroupBaseDN != saved.GroupBaseDN {
		t.Fatalf("a failed check changed the settings: %+v", h.store.ldap)
	}
}

func TestPutLDAPSettingsValidates(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	for name, edit := range map[string]func(map[string]any){
		"http url":              func(b map[string]any) { b["url"] = "https://ldap.example.org" },
		"no bind dn":            func(b map[string]any) { delete(b, "bind_dn") },
		"bad filter":            func(b map[string]any) { b["user_filter"] = "(uid=" },
		"bad attribute":         func(b map[string]any) { b["username_attribute"] = "uid=*" },
		"empty password":        func(b map[string]any) { b["bind_password"] = "" },
		"starttls + ldaps":      func(b map[string]any) { b["url"] = "ldaps://ldap.example.org"; b["start_tls"] = true },
		"plain ldap:// in prod": func(b map[string]any) { b["url"] = "ldap://ldap.example.org" },
		"unknown field":         func(b map[string]any) { b["bind_pw"] = "x" },
	} {
		b := ldapBody(dir.URL)
		edit(b)
		if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Bad input never reaches the directory.
	if b := dir.Binds(); len(b) != 0 {
		t.Fatalf("binds = %v", b)
	}
	if h.store.ldap != nil {
		t.Fatal("saved")
	}
}

// Ceyda's #65 review: the stored bind password stays with the connection
// it was given for. A PUT that changes url, start_tls or bind_dn without a
// new password is refused before anything is dialled, so it cannot send the
// stored password to another server, not even in two steps through a
// disabled save.
func TestPutLDAPSettingsKeepsThePasswordWithItsConnection(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL)); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	evil := testDirectory(t) // someone else's server
	saved := *h.store.ldap

	const want = "bind_password is required when url, start_tls or bind_dn change"
	for name, edit := range map[string]func(map[string]any){
		"another url":           func(b map[string]any) { b["url"] = evil.URL },
		"another url, disabled": func(b map[string]any) { b["url"] = evil.URL; b["enabled"] = false },
		"another bind_dn":       func(b map[string]any) { b["bind_dn"] = "uid=ada,ou=people,dc=example,dc=org" },
		"start_tls":             func(b map[string]any) { b["start_tls"] = true },
	} {
		b := ldapBody(dir.URL)
		delete(b, "bind_password")
		edit(b)
		if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusBadRequest || errorOf(t, rec) != want {
			t.Errorf("%s: %d %s, want 400 %q", name, rec.Code, rec.Body, want)
		}
	}
	if b := evil.Binds(); len(b) != 0 {
		t.Fatalf("the other server got binds: %v", b)
	}
	if h.store.ldap.URL != saved.URL || h.store.ldap.BindDN != saved.BindDN || h.store.ldap.StartTLS {
		t.Fatalf("a refused PUT changed the connection: %+v", h.store.ldap)
	}

	// The same connection reuses the stored password.
	b := ldapBody(dir.URL)
	delete(b, "bind_password")
	b["user_filter"] = "(objectClass=inetOrgPerson)"
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusOK {
		t.Fatalf("same connection, no password: %d %s", rec.Code, rec.Body)
	}
	// A new connection with its own password is fine.
	b = ldapBody(evil.URL)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusOK {
		t.Fatalf("another url with its password: %d %s", rec.Code, rec.Body)
	}
}

// Ceyda's #65 review: LDAP can be turned off while the directory is down.
func TestDisableLDAPWithTheDirectoryDown(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL)); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	dir.Close()
	b := ldapBody(dir.URL)
	delete(b, "bind_password")
	b["enabled"] = false
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusOK || decode[LDAPSettings](t, rec).Enabled {
		t.Fatalf("disable with the directory down: %d %s", rec.Code, rec.Body)
	}
	// Enabling again checks, and fails while the directory is down.
	b["enabled"] = true
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusBadRequest {
		t.Fatalf("enable with the directory down: %d, want 400", rec.Code)
	}
	if h.store.ldap.Enabled {
		t.Fatal("enabled after a failed check")
	}
}

// Bilge's #65 review: id_attribute cannot change while links exist.
func TestPutLDAPSettingsIDAttributeLocked(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL)); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	h.store.mu.Lock()
	h.store.ldapLinked = true
	h.store.mu.Unlock()
	b := ldapBody(dir.URL)
	b["id_attribute"] = "uid"
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b); rec.Code != http.StatusConflict || !strings.Contains(errorOf(t, rec), "id_attribute cannot change") {
		t.Fatalf("id_attribute change with links: %d %s, want 409", rec.Code, rec.Body)
	}
}

func TestPutLDAPSettingsWithoutKey(t *testing.T) {
	h := newHarness(t)
	h.setOIDC(authsvc.OIDCSettings{})
	dir := testDirectory(t)
	if rec := h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL)); rec.Code != http.StatusServiceUnavailable || !strings.Contains(errorOf(t, rec), "GIT2_SECRET_KEY") {
		t.Fatalf("no key: %d %s", rec.Code, rec.Body)
	}
}

func TestLDAPGroupMappings(t *testing.T) {
	h := newHarness(t)
	team := h.createTeam("payments")
	path := "/api/admin/ldap/group-mappings"

	rec := h.do(http.MethodPost, path, h.adminToken, map[string]any{"group_dn": "CN=Payments-Dev, OU=Groups,DC=example,DC=org", "team_id": team.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	m := decode[LDAPGroupMapping](t, rec)
	if m.GroupDN != "cn=payments-dev,ou=groups,dc=example,dc=org" || m.Role != authsvc.RoleMember || m.TeamName != "payments" {
		t.Fatalf("mapping = %+v", m)
	}
	// The same group in another spelling is the same mapping.
	if rec := h.do(http.MethodPost, path, h.adminToken, map[string]any{"group_dn": "cn=payments-dev,ou=groups,dc=example,dc=org", "team_id": team.ID, "role": "maintainer"}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}
	for name, body := range map[string]map[string]any{
		"unknown team": {"group_dn": "cn=x,dc=example,dc=org", "team_id": uuid.New()},
		"no team":      {"group_dn": "cn=x,dc=example,dc=org"},
		"bad dn":       {"group_dn": "payments", "team_id": team.ID},
		"bad role":     {"group_dn": "cn=x,dc=example,dc=org", "team_id": team.ID, "role": "admin"},
		"bad team id":  {"group_dn": "cn=x,dc=example,dc=org", "team_id": "nope"},
	} {
		if rec := h.do(http.MethodPost, path, h.adminToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	rec = h.do(http.MethodGet, path, h.adminToken, nil)
	if list := decode[map[string][]LDAPGroupMapping](t, rec)["mappings"]; rec.Code != http.StatusOK || len(list) != 1 || list[0].ID != m.ID {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do(http.MethodDelete, path+"/"+m.ID.String(), h.adminToken, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	for _, id := range []string{m.ID.String(), "not-a-uuid"} {
		if rec := h.do(http.MethodDelete, path+"/"+id, h.adminToken, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("delete %s: %d", id, rec.Code)
		}
	}
	rec = h.do(http.MethodGet, path, h.adminToken, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"mappings":[]}` {
		t.Fatalf("empty list: %s", rec.Body)
	}
}

func TestLDAPDatabaseFaultIsNotUnauthorized(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	team := h.createTeam("payments")
	h.store.mu.Lock()
	h.store.teamFail = errors.New("connection refused")
	h.store.mu.Unlock()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/admin/ldap", nil},
		{http.MethodPut, "/api/admin/ldap", ldapBody(dir.URL)},
		{http.MethodDelete, "/api/admin/ldap", nil},
		{http.MethodGet, "/api/admin/ldap/group-mappings", nil},
		{http.MethodPost, "/api/admin/ldap/group-mappings", map[string]any{"group_dn": "cn=x,dc=example,dc=org", "team_id": team.ID}},
		{http.MethodDelete, "/api/admin/ldap/group-mappings/" + uuid.NewString(), nil},
	} {
		if rec := h.do(c.method, c.path, h.adminToken, c.body); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
