package authsvc

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/git2-project/git2/internal/ldaptest"
	"github.com/git2-project/git2/internal/secretbox"
	"github.com/google/uuid"
)

const (
	ldapServiceDN = "cn=git2,ou=services,dc=example,dc=org"
	ldapServicePW = "service-secret"
	ldapPeople    = "ou=people,dc=example,dc=org"
	ldapGroups    = "ou=groups,dc=example,dc=org"
	devsDN        = "cn=devs,ou=groups,dc=example,dc=org"
	leadsDN       = "cn=leads,ou=groups,dc=example,dc=org"
)

func person(uid, mail, password string) ldaptest.Entry {
	return ldaptest.Entry{
		DN:       "uid=" + uid + "," + ldapPeople,
		Password: password,
		Attrs: map[string][]string{
			"objectClass": {"person", "inetOrgPerson"},
			"uid":         {uid},
			"mail":        {mail},
			"entryUUID":   {"uuid-" + uid},
		},
	}
}

func group(dn string, members ...string) ldaptest.Entry {
	var ms []string
	for _, m := range members {
		ms = append(ms, "uid="+m+","+ldapPeople)
	}
	return ldaptest.Entry{DN: dn, Attrs: map[string][]string{"objectClass": {"groupOfNames"}, "member": ms}}
}

func testBox(t *testing.T) *secretbox.Box {
	t.Helper()
	key := make([]byte, secretbox.KeySize)
	_, _ = rand.Read(key)
	box, err := secretbox.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// membership is a team_members row as the LDAP sync sees it.
type membership struct {
	role     Role
	fromLDAP bool
}

// memLDAP is an in-memory LDAPSignInStore with the rules of
// 011_auth_ldap.sql and PostgresStore.SyncLDAPTeams.
type memLDAP struct {
	*memStore
	mu         sync.Mutex
	settings   *LDAPSettings
	identities map[string]uuid.UUID // subject → user
	mappings   []LDAPGroupMapping
	members    map[uuid.UUID]map[uuid.UUID]membership // team → user
	syncFail   error
	// beforeCreate runs before a first sign-in creates its account, to play
	// a concurrent first sign-in of the same entry.
	beforeCreate func()
}

func (s *memLDAP) GetLDAPSettings(context.Context) (LDAPSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memStore.fail != nil {
		return LDAPSettings{}, s.memStore.fail
	}
	if s.settings == nil {
		return LDAPSettings{}, ErrLDAPNotConfigured
	}
	return *s.settings, nil
}

func (s *memLDAP) FindUserByLDAPSubject(ctx context.Context, subject string) (User, error) {
	s.mu.Lock()
	id, ok := s.identities[subject]
	s.mu.Unlock()
	if !ok {
		return User{}, ErrNotFound
	}
	return s.memStore.FindByID(ctx, id)
}

func (s *memLDAP) linkLocked(subject string, userID uuid.UUID) error {
	if _, ok := s.identities[subject]; ok {
		return ErrIdentityTaken
	}
	for _, u := range s.identities {
		if u == userID {
			return ErrIdentityTaken
		}
	}
	s.identities[subject] = userID
	return nil
}

func (s *memLDAP) LinkLDAPIdentity(_ context.Context, subject string, userID uuid.UUID, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkLocked(subject, userID)
}

// CreateUserWithLDAPIdentity inserts the user before the identity, as
// PostgresStore does, so a concurrent first sign-in shows up as
// ErrEmailExists, as it does in Postgres.
func (s *memLDAP) CreateUserWithLDAPIdentity(ctx context.Context, u User, subject, _ string) (User, error) {
	if s.beforeCreate != nil {
		s.beforeCreate()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	created, err := s.memStore.Create(ctx, u)
	if err != nil {
		return User{}, err
	}
	if err := s.linkLocked(subject, created.ID); err != nil {
		s.memStore.mu.Lock()
		delete(s.memStore.users, created.ID)
		s.memStore.mu.Unlock()
		return User{}, err
	}
	return created, nil
}

func (s *memLDAP) TouchLDAPIdentity(context.Context, string, string) error { return nil }

func (s *memLDAP) SyncLDAPTeams(_ context.Context, userID uuid.UUID, groupDNs []string, complete bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.syncFail != nil {
		return s.syncFail
	}
	wanted := map[uuid.UUID]Role{}
	for _, m := range s.mappings {
		if slices.Contains(groupDNs, m.GroupDN) && wanted[m.TeamID] != RoleMaintainer {
			wanted[m.TeamID] = m.Role
		}
	}
	for team, users := range s.members {
		if m, ok := users[userID]; ok && m.fromLDAP && complete {
			if _, keep := wanted[team]; !keep {
				delete(users, userID)
			}
		}
	}
	for team, role := range wanted {
		if s.members[team] == nil {
			s.members[team] = map[uuid.UUID]membership{}
		}
		if m, ok := s.members[team][userID]; !ok || (m.fromLDAP && complete) {
			s.members[team][userID] = membership{role: role, fromLDAP: true}
		}
	}
	return nil
}

func (s *memLDAP) teamsOf(userID uuid.UUID) map[uuid.UUID]membership {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uuid.UUID]membership{}
	for team, users := range s.members {
		if m, ok := users[userID]; ok {
			out[team] = m
		}
	}
	return out
}

type ldapHarness struct {
	*harness
	ldap *memLDAP
	dir  *ldaptest.Server
	// dirCopy is the LDAPDirectory the handler has, same key.
	dirCopy LDAPDirectory
	devs    uuid.UUID // team mapped from devs as member
	leads   uuid.UUID // team mapped from devs as member and leads as maintainer
}

func newLDAPHarness(t *testing.T, entries ...ldaptest.Entry) *ldapHarness {
	t.Helper()
	return newLDAPHarnessWith(t, nil, entries...)
}

// newLDAPHarnessWith lets a test change the LDAPDirectory the handler gets.
func newLDAPHarnessWith(t *testing.T, tweak func(*LDAPDirectory), entries ...ldaptest.Entry) *ldapHarness {
	t.Helper()
	service := ldaptest.Entry{DN: ldapServiceDN, Password: ldapServicePW, Attrs: map[string][]string{"objectClass": {"applicationProcess"}}}
	if entries == nil {
		entries = []ldaptest.Entry{
			person("ada", "ada@example.com", "ada-pass"),
			person("bob", "bob@example.com", "bob-pass"),
			group(devsDN, "ada", "bob"),
			group(leadsDN, "ada"),
		}
	}
	dir := ldaptest.New(t, ldapServiceDN, append([]ldaptest.Entry{service}, entries...)...)
	ldapDir := LDAPDirectory{Box: testBox(t)}
	if tweak != nil {
		tweak(&ldapDir)
	}
	sealed, err := ldapDir.SealBindPassword(ldapServicePW)
	if err != nil {
		t.Fatal(err)
	}
	settings := LDAPSettings{URL: dir.URL, BindDN: ldapServiceDN, SealedBindPassword: sealed,
		UserBaseDN: ldapPeople, GroupBaseDN: ldapGroups, Enabled: true}
	settings.ApplyDefaults()

	devs, leads := uuid.New(), uuid.New()
	store := &memLDAP{
		settings:   &settings,
		identities: map[string]uuid.UUID{},
		members:    map[uuid.UUID]map[uuid.UUID]membership{},
		mappings: []LDAPGroupMapping{
			{ID: uuid.New(), GroupDN: devsDN, TeamID: devs, Role: RoleMember},
			{ID: uuid.New(), GroupDN: devsDN, TeamID: leads, Role: RoleMember},
			{ID: uuid.New(), GroupDN: leadsDN, TeamID: leads, Role: RoleMaintainer},
		},
	}
	h := newHarnessWith(t, func(d *Deps, m *memStore) {
		store.memStore = m
		d.LDAPStore = store
		d.LDAP = ldapDir
	})
	return &ldapHarness{harness: h, ldap: store, dir: dir, dirCopy: ldapDir, devs: devs, leads: leads}
}

func (h *ldapHarness) ldapLogin(username, password string) (int, string) {
	h.t.Helper()
	rec := h.do(http.MethodPost, "/api/auth/ldap/login", "", LDAPLoginRequest{Username: username, Password: password})
	if rec.Code == http.StatusOK && (rec.Header().Get("X-Access-Token") == "" || rec.Header().Get("X-Refresh-Token") == "") {
		h.t.Fatalf("signed in without tokens in the headers: %v", rec.Header())
	}
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "token") {
		h.t.Fatalf("a token in the body: %s", rec.Body)
	}
	return rec.Code, rec.Body.String()
}

// passwordless makes an account without a password, as OIDC sign-in does.
func (h *ldapHarness) passwordless(email, username string) User {
	h.t.Helper()
	u, err := h.store.Create(context.Background(), User{Email: email, Username: username, IsActive: true, Role: RoleUser})
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

func (h *ldapHarness) user(email string) User {
	h.t.Helper()
	u, err := h.store.FindByEmail(context.Background(), email)
	if err != nil {
		h.t.Fatalf("find %s: %v", email, err)
	}
	return u
}

func TestLDAPStatus(t *testing.T) {
	h := newLDAPHarness(t)
	status := func() bool {
		rec := h.do(http.MethodGet, "/api/auth/ldap", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d %s", rec.Code, rec.Body)
		}
		return strings.Contains(rec.Body.String(), `"enabled":true`)
	}
	if !status() {
		t.Fatal("configured and enabled, but off")
	}
	h.ldap.settings.Enabled = false
	if status() {
		t.Fatal("disabled, but on")
	}
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusNotFound {
		t.Fatalf("sign-in while disabled: %d", code)
	}
	h.ldap.settings = nil
	if status() {
		t.Fatal("not configured, but on")
	}

	// Without GIT2_SECRET_KEY LDAP is off, whatever is stored.
	off := newHarnessWith(t, func(d *Deps, m *memStore) { d.LDAPStore = &memLDAP{memStore: m} })
	if rec := off.do(http.MethodGet, "/api/auth/ldap", "", nil); !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("no key: %s", rec.Body)
	}
}

func TestLDAPFirstSignInCreatesTheAccount(t *testing.T) {
	h := newLDAPHarness(t)
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", code, body)
	}
	u := h.user("ada@example.com")
	if u.Username != "ada" || u.PasswordHash != "" || u.Role != RoleUser || !u.IsActive {
		t.Fatalf("account = %+v", u)
	}
	// The account cannot use the password sign-in.
	if rec := h.do(http.MethodPost, "/api/auth/login", "", LoginRequest{Email: "ada@example.com", Password: "ada-pass"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("password sign-in of an LDAP account: %d", rec.Code)
	}

	// FR-24: devs → devs (member); devs and leads → leads (maintainer wins).
	teams := h.ldap.teamsOf(u.ID)
	if len(teams) != 2 || teams[h.devs].role != RoleMember || teams[h.leads].role != RoleMaintainer {
		t.Fatalf("teams = %+v", teams)
	}

	// The second sign-in finds the same account.
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("second sign-in: %d", code)
	}
	if n := len(h.store.users); n != 1 {
		t.Fatalf("%d accounts, want 1", n)
	}
}

func TestLDAPRefusesBadCredentials(t *testing.T) {
	h := newLDAPHarness(t)
	for _, c := range []struct {
		name, user, pass string
		want             int
	}{
		{"wrong password", "ada", "nope", http.StatusUnauthorized},
		{"unknown user", "zoe", "whatever", http.StatusUnauthorized},
		{"the service account's name", "git2", ldapServicePW, http.StatusUnauthorized},
		{"empty password", "ada", "", http.StatusBadRequest},
		{"empty username", " ", "x", http.StatusBadRequest},
		{"wildcard username", "*", "ada-pass", http.StatusUnauthorized},
		{"filter injection", "ada)(uid=*", "ada-pass", http.StatusUnauthorized},
		{"too long", strings.Repeat("a", 300), "x", http.StatusUnauthorized},
	} {
		if code, body := h.ldapLogin(c.user, c.pass); code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, code, body, c.want)
		}
	}
	if len(h.store.users) != 0 {
		t.Fatal("an account was created")
	}
	// The username reached the directory escaped.
	for _, f := range h.dir.Filters() {
		if strings.Contains(f, "(uid=*)") || strings.Contains(f, "(uid=ada)(uid=*") {
			t.Fatalf("unescaped filter %q", f)
		}
	}
}

// An empty password is an anonymous bind, which the test directory accepts
// like a real one: Authenticate must refuse it before it binds.
func TestLDAPEmptyPasswordNeverBinds(t *testing.T) {
	h := newLDAPHarness(t)
	_, err := h.dirCopy.Authenticate(context.Background(), *h.ldap.settings, "ada", "")
	if !errors.Is(err, ErrLDAPBadCredentials) {
		t.Fatalf("err = %v", err)
	}
	if b := h.dir.Binds(); len(b) != 0 {
		t.Fatalf("binds = %v, want none", b)
	}
}

func TestLDAPUsernameIsAmbiguous(t *testing.T) {
	twin := person("ada", "ada2@example.com", "ada-pass")
	twin.DN = "uid=ada,ou=contractors,ou=people,dc=example,dc=org"
	twin.Attrs["entryUUID"] = []string{"uuid-ada-2"}
	h := newLDAPHarness(t, person("ada", "ada@example.com", "ada-pass"), twin)
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusUnauthorized {
		t.Fatalf("two entries with uid=ada: %d, want 401", code)
	}
}

// An account without a password (made by OIDC, say) is linked by email.
func TestLDAPLinksAnAccountWithTheSameEmail(t *testing.T) {
	h := newLDAPHarness(t)
	sso := h.passwordless("ada@example.com", "ada-sso")
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", code, body)
	}
	if h.ldap.identities["uuid-ada"] != sso.ID || len(h.store.users) != 1 {
		t.Fatalf("not linked to the existing account: %v", h.ldap.identities)
	}
}

// Ceyda's #65 review: someone registers the victim's address with their
// own password before the victim's first LDAP sign-in. Linking would hand
// them the victim's teams, and their repositories, through the sync. An
// account with a password is never linked.
func TestLDAPDoesNotLinkAnAccountWithAPassword(t *testing.T) {
	h := newLDAPHarness(t)
	h.register("ada@example.com", "ada-local") // the pre-registered account
	code, body := h.ldapLogin("ada", "ada-pass")
	if code != http.StatusConflict || !strings.Contains(body, "belongs to a git2 account with a password; sign in with that password") {
		t.Fatalf("sign-in: %d %s, want 409", code, body)
	}
	u := h.user("ada@example.com")
	if len(h.ldap.identities) != 0 || len(h.ldap.teamsOf(u.ID)) != 0 || len(h.store.users) != 1 {
		t.Fatalf("linked, synced or created: identities %v, teams %v, %d users", h.ldap.identities, h.ldap.teamsOf(u.ID), len(h.store.users))
	}
}

func TestLDAPRefusesAnEmailLinkedToAnotherEntry(t *testing.T) {
	h := newLDAPHarness(t)
	h.register("ada@example.com", "ada-local")
	h.ldap.identities["uuid-someone-else"] = h.user("ada@example.com").ID
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusConflict {
		t.Fatalf("sign-in: %d %s, want 409", code, body)
	}
}

// An admin account is never linked by email: whoever can set their mail
// attribute in the directory would get the admin role.
func TestLDAPDoesNotLinkAnAdminAccount(t *testing.T) {
	h := newLDAPHarness(t)
	h.register("ada@example.com", "ada-local")
	h.store.setRole("ada@example.com", RoleAdmin)
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusConflict || !strings.Contains(body, "administrator account") {
		t.Fatalf("sign-in: %d %s, want 409", code, body)
	}
	if len(h.ldap.identities) != 0 || len(h.store.users) != 1 {
		t.Fatalf("linked or created: identities %v, %d users", h.ldap.identities, len(h.store.users))
	}
	// The admin still signs in with the password.
	h.login("ada@example.com")

	// A user account without a password and with a matching email is still
	// linked.
	h.passwordless("bob@example.com", "bob-sso")
	if code, body := h.ldapLogin("bob", "bob-pass"); code != http.StatusOK {
		t.Fatalf("bob: %d %s", code, body)
	}
	if h.ldap.identities["uuid-bob"] != h.user("bob@example.com").ID {
		t.Fatal("bob's account was not linked")
	}
}

func TestLDAPPicksAFreeUsername(t *testing.T) {
	h := newLDAPHarness(t)
	h.register("someone@example.com", "ada")
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", code, body)
	}
	if u := h.user("ada@example.com"); u.Username != "ada-2" {
		t.Fatalf("username = %q, want ada-2", u.Username)
	}
}

func TestLDAPRefusesADisabledAccount(t *testing.T) {
	h := newLDAPHarness(t)
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatal("first sign-in failed")
	}
	h.store.setActive("ada@example.com", false)
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusForbidden || !strings.Contains(body, "disabled") {
		t.Fatalf("disabled: %d %s", code, body)
	}
}

func TestLDAPEntryWithoutEmailOrID(t *testing.T) {
	noMail := person("ada", "", "ada-pass")
	delete(noMail.Attrs, "mail")
	noID := person("bob", "bob@example.com", "bob-pass")
	delete(noID.Attrs, "entryUUID")
	h := newLDAPHarness(t, noMail, noID, group(devsDN, "ada", "bob"))
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusForbidden || !strings.Contains(body, "email") {
		t.Fatalf("no mail: %d %s", code, body)
	}
	if code, body := h.ldapLogin("bob", "bob-pass"); code != http.StatusForbidden || !strings.Contains(body, "entryUUID") {
		t.Fatalf("no entryUUID: %d %s", code, body)
	}
}

func TestLDAPTeamsFollowTheDirectory(t *testing.T) {
	h := newLDAPHarness(t)
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatal("sign-in failed")
	}
	ada := h.user("ada@example.com")

	// An admin adds ada to a team no group maps to, and takes over her
	// devs membership by changing it: sync leaves both alone.
	manual := uuid.New()
	h.ldap.members[manual] = map[uuid.UUID]membership{ada.ID: {role: RoleMember}}
	h.ldap.members[h.devs][ada.ID] = membership{role: RoleMaintainer}

	// Ada leaves leads and devs.
	h.dir.Put(group(leadsDN))
	h.dir.Put(group(devsDN, "bob"))
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatal("sign-in failed")
	}
	teams := h.ldap.teamsOf(ada.ID)
	if _, ok := teams[h.leads]; ok {
		t.Fatalf("still in leads: %+v", teams)
	}
	if teams[manual] != (membership{role: RoleMember}) || teams[h.devs] != (membership{role: RoleMaintainer}) {
		t.Fatalf("an admin-made membership changed: %+v", teams)
	}

	// Back in leads only: leads is maintainer again.
	h.dir.Put(group(leadsDN, "ada"))
	h.ldapLogin("ada", "ada-pass")
	if m := h.ldap.teamsOf(ada.ID)[h.leads]; m != (membership{role: RoleMaintainer, fromLDAP: true}) {
		t.Fatalf("leads = %+v", m)
	}
}

// Bilge's #65 review: when the directory has more groups for the user than
// are read, the list is partial, so the sync adds and never removes or
// lowers. Here only one group is read per search, and ada is in two.
func TestLDAPTruncatedGroupsRemoveNothing(t *testing.T) {
	h := newLDAPHarnessWith(t, func(d *LDAPDirectory) { d.MaxGroups = 1 })
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatal("sign-in failed")
	}
	ada := h.user("ada@example.com")
	// As after an earlier, complete sync: devs member, leads maintainer.
	h.ldap.mu.Lock()
	h.ldap.members[h.devs] = map[uuid.UUID]membership{ada.ID: {role: RoleMember, fromLDAP: true}}
	h.ldap.members[h.leads] = map[uuid.UUID]membership{ada.ID: {role: RoleMaintainer, fromLDAP: true}}
	h.ldap.mu.Unlock()
	before := h.ldap.teamsOf(ada.ID)

	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatal("sign-in with a partial group list failed")
	}
	if after := h.ldap.teamsOf(ada.ID); !maps.Equal(after, before) {
		t.Errorf("a partial group list changed memberships:\n before %+v\n after  %+v", before, after)
	}
}

func TestLDAPWithoutGroupsLeavesTeamsAlone(t *testing.T) {
	h := newLDAPHarness(t)
	h.ldap.settings.GroupBaseDN = ""
	h.ldap.syncFail = errors.New("sync must not run")
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", code, body)
	}
}

func TestLDAPDirectoryDown(t *testing.T) {
	h := newLDAPHarness(t)
	h.register("local@example.com", "local")
	h.dir.Close()
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusServiceUnavailable || !strings.Contains(body, "sign-in provider unavailable") {
		t.Fatalf("directory down: %d %s", code, body)
	}
	// UC-06 E2: password sign-in still works.
	h.login("local@example.com")
}

func TestLDAPWrongServicePasswordIsUnavailable(t *testing.T) {
	h := newLDAPHarness(t)
	sealed, _ := h.dirCopy.SealBindPassword("not-the-password")
	h.ldap.settings.SealedBindPassword = sealed
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusServiceUnavailable {
		t.Fatalf("bad service password: %d, want 503 (not the user's fault)", code)
	}
}

func TestLDAPDatabaseFaultIsNotUnauthorized(t *testing.T) {
	h := newLDAPHarness(t)
	h.ldap.syncFail = errors.New("connection refused")
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusServiceUnavailable {
		t.Fatalf("sync fault: %d", code)
	}
	h.ldap.syncFail = nil
	h.store.setFail(errors.New("connection refused"))
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusServiceUnavailable {
		t.Fatalf("settings fault: %d", code)
	}
	if rec := h.do(http.MethodGet, "/api/auth/ldap", "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status with a fault: %d", rec.Code)
	}
}

func TestLDAPDirectoryCheck(t *testing.T) {
	h := newLDAPHarness(t)
	s := *h.ldap.settings
	ctx := context.Background()
	if err := h.dirCopy.Check(ctx, s, ldapServicePW); err != nil {
		t.Fatalf("good settings: %v", err)
	}
	var in *InputError
	if err := h.dirCopy.Check(ctx, s, "wrong"); !errors.As(err, &in) || !strings.Contains(err.Error(), "bind") {
		t.Fatalf("wrong bind password: %v", err)
	}
	bad := s
	bad.GroupBaseDN = "ou=nowhere,dc=example,dc=org"
	if err := h.dirCopy.Check(ctx, bad, ldapServicePW); !errors.As(err, &in) || !strings.Contains(err.Error(), "ou=nowhere") {
		t.Fatalf("missing group base: %v", err)
	}
	h.dir.Close()
	if err := h.dirCopy.Check(ctx, s, ldapServicePW); !errors.As(err, &in) || !strings.Contains(err.Error(), "connect") {
		t.Fatalf("directory down: %v", err)
	}
}

func TestCheckLDAPSettings(t *testing.T) {
	good := LDAPSettings{URL: "ldaps://ldap.example.org", BindDN: ldapServiceDN, UserBaseDN: ldapPeople}
	good.ApplyDefaults()
	if err := CheckLDAPSettings(good); err != nil {
		t.Fatalf("good: %v", err)
	}
	if good.UsernameAttribute != "uid" || good.IDAttribute != "entryUUID" || good.GroupMemberAttribute != "member" {
		t.Fatalf("defaults: %+v", good)
	}
	for name, edit := range map[string]func(*LDAPSettings){
		"http url":          func(s *LDAPSettings) { s.URL = "https://ldap.example.org" },
		"url with path":     func(s *LDAPSettings) { s.URL = "ldap://ldap.example.org/dc=x" },
		"url with user":     func(s *LDAPSettings) { s.URL = "ldap://me:pw@ldap.example.org" },
		"starttls on ldaps": func(s *LDAPSettings) { s.StartTLS = true },
		"no bind dn":        func(s *LDAPSettings) { s.BindDN = "" },
		"bad bind dn":       func(s *LDAPSettings) { s.BindDN = "not a dn" },
		"no user base":      func(s *LDAPSettings) { s.UserBaseDN = "" },
		"bad group base":    func(s *LDAPSettings) { s.GroupBaseDN = "nope" },
		"bad user filter":   func(s *LDAPSettings) { s.UserFilter = "(objectClass=person" },
		"filter w/o parens": func(s *LDAPSettings) { s.UserFilter = "objectClass=person" },
		"bad group filter":  func(s *LDAPSettings) { s.GroupFilter = "((" },
		"bad attribute":     func(s *LDAPSettings) { s.UsernameAttribute = "uid)(x" },
		"attribute with ws": func(s *LDAPSettings) { s.EmailAttribute = "ma il" },
		"bad member attr":   func(s *LDAPSettings) { s.GroupMemberAttribute = "*" },
		"bad id attribute":  func(s *LDAPSettings) { s.IDAttribute = "-x" },
		"overlong bind dn":  func(s *LDAPSettings) { s.BindDN = "cn=" + strings.Repeat("a", 1030) },
		"overlong url":      func(s *LDAPSettings) { s.URL = "ldap://" + strings.Repeat("a", 2050) },
	} {
		s := good
		edit(&s)
		if err := CheckLDAPSettings(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	plain := good
	plain.URL, plain.StartTLS = "ldap://ldap.example.org:389", true
	if err := CheckLDAPSettings(plain); err != nil {
		t.Fatalf("ldap:// with StartTLS: %v", err)
	}
	// The Active Directory settings of docs/design/ldap-v0.md.
	ad := good
	ad.UserFilter = "(&(objectClass=user)(!(userAccountControl:1.2.840.113556.1.4.803:=2)))"
	ad.UsernameAttribute, ad.IDAttribute = "sAMAccountName", "objectGUID"
	if err := CheckLDAPSettings(ad); err != nil {
		t.Fatalf("Active Directory: %v", err)
	}
	if err := CheckLDAPSettings(LDAPSettings{}); err == nil || !strings.Contains(err.Error(), "bind_dn is required") {
		t.Fatalf("empty: %v", err)
	}
}

func TestNormalizeDN(t *testing.T) {
	for in, want := range map[string]string{
		"CN=Devs, OU=Groups,DC=Example,DC=org":  "cn=devs,ou=groups,dc=example,dc=org",
		" cn=devs,ou=groups,dc=example,dc=org ": "cn=devs,ou=groups,dc=example,dc=org",
	} {
		if got, err := NormalizeDN(in); err != nil || got != want {
			t.Errorf("NormalizeDN(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "devs", strings.Repeat("a", 1100)} {
		if _, err := NormalizeDN(bad); err == nil {
			t.Errorf("NormalizeDN(%q) accepted", bad)
		}
	}
}

func TestLDAPSubject(t *testing.T) {
	if got := ldapSubject([]byte("1f0c2a3e-0000-1000-8000-00aa00bb00cc")); got != "1f0c2a3e-0000-1000-8000-00aa00bb00cc" {
		t.Fatalf("entryUUID: %q", got)
	}
	if got := ldapSubject([]byte{0x00, 0xff, 0x10}); got != "hex:00ff10" {
		t.Fatalf("objectGUID: %q", got)
	}
	if ldapSubject(nil) != "" {
		t.Fatal("empty")
	}
}

// Ceyda's #65 review: two first sign-ins of one entry at once. The loser's
// user insert hits the winner's email; it must find the winner's account,
// not answer "belongs to another git2 account".
func TestLDAPConcurrentFirstSignIn(t *testing.T) {
	h := newLDAPHarness(t)
	h.ldap.beforeCreate = func() {
		h.ldap.beforeCreate = nil
		if _, err := h.ldap.CreateUserWithLDAPIdentity(context.Background(),
			User{Email: "ada@example.com", Username: "ada", IsActive: true, Role: RoleUser}, "uuid-ada", ""); err != nil {
			t.Errorf("the other sign-in: %v", err)
		}
	}
	if code, body := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s, want 200 as the account the other sign-in made", code, body)
	}
	if len(h.store.users) != 1 {
		t.Fatalf("%d users", len(h.store.users))
	}
}

// Ceyda's #65 review: a directory that answers a locked account with 53
// (or an expired one with 19) gives the same 401 as a wrong password or an
// unknown user, so a caller without the password learns nothing.
func TestLDAPAnyBindRefusalIsUnauthorized(t *testing.T) {
	locked := person("ada", "ada@example.com", "ada-pass")
	locked.BindResult = 53
	expired := person("bob", "bob@example.com", "bob-pass")
	expired.BindResult = 19
	h := newLDAPHarness(t, locked, expired)
	for _, c := range []struct{ user, pass string }{{"ada", "ada-pass"}, {"bob", "bob-pass"}, {"nobody", "x"}} {
		code, body := h.ldapLogin(c.user, c.pass)
		if code != http.StatusUnauthorized || !strings.Contains(body, "invalid credentials") {
			t.Errorf("%s: %d %s, want 401 invalid credentials", c.user, code, body)
		}
	}
}

// Bilge's #65 review: a few wrong passwords for one username, from any
// IP, must not lock the person out at the directory. After ldapFailLimit
// failures, git2 answers 429 without a bind.
func TestLDAPFailuresPerUsername(t *testing.T) {
	h := newLDAPHarness(t)
	for i := range ldapFailLimit {
		if code, _ := h.ldapLogin("ada", "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d, want 401", i+1, code)
		}
	}
	binds := len(h.dir.Binds())
	rec := h.do(http.MethodPost, "/api/auth/ldap/login", "", LDAPLoginRequest{Username: " ADA ", Password: "ada-pass"})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "900" {
		t.Fatalf("over the limit, other case and spaces: %d Retry-After %q, want 429 and 900", rec.Code, rec.Header().Get("Retry-After"))
	}
	if len(h.dir.Binds()) != binds {
		t.Fatal("the directory was contacted over the limit")
	}
	// Another username is not affected.
	if code, _ := h.ldapLogin("bob", "bob-pass"); code != http.StatusOK {
		t.Fatalf("bob: %d", code)
	}
	// The window ends; a success clears the count.
	h.mr.FastForward(ldapFailWindow + time.Second)
	h.ldapLogin("ada", "wrong")
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("after the window: %d", code)
	}
	for range ldapFailLimit - 1 {
		h.ldapLogin("ada", "wrong")
	}
	if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusOK {
		t.Fatalf("a success did not clear the count: %d", code)
	}
}

// A directory outage is not counted against the username.
func TestLDAPOutageDoesNotCountAsFailure(t *testing.T) {
	h := newLDAPHarness(t)
	h.dir.Close()
	for range ldapFailLimit + 1 {
		if code, _ := h.ldapLogin("ada", "ada-pass"); code != http.StatusServiceUnavailable {
			t.Fatalf("directory down: %d, want 503", code)
		}
	}
	if n, _ := h.mr.Get("ldap-fail:ada"); n != "" {
		t.Fatalf("outages counted: %q", n)
	}
}

// Ceyda's #65 review: the guards that no test proved.
func TestLDAPLoginLimits(t *testing.T) {
	h := newLDAPHarness(t)
	// Over the length caps: refused without contacting the directory.
	for _, req := range []LDAPLoginRequest{
		{Username: strings.Repeat("a", maxLDAPUsername+1), Password: "x"},
		{Username: "ada", Password: strings.Repeat("p", maxLDAPPassword+1)},
	} {
		if rec := h.do(http.MethodPost, "/api/auth/ldap/login", "", req); rec.Code != http.StatusUnauthorized {
			t.Errorf("over the cap: %d, want 401", rec.Code)
		}
	}
	if n := len(h.dir.Binds()); n != 0 {
		t.Errorf("%d binds for requests over the caps", n)
	}
	// The per-IP limit: ldapLoginLimit sign-ins a minute.
	for range ldapLoginLimit - 2 {
		h.ldapLogin("bob", "bob-pass")
	}
	if rec := h.do(http.MethodPost, "/api/auth/ldap/login", "", LDAPLoginRequest{Username: "bob", Password: "bob-pass"}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("past the per-IP limit: %d, want 429", rec.Code)
	}
}

// Ceyda's #65 review: the entry's DN is escaped in the group filter. A DN
// with "*" would otherwise be a wildcard and match other people's groups.
func TestLDAPGroupFilterEscapesTheDN(t *testing.T) {
	star := person("a*", "star@example.com", "star-pass")
	h := newLDAPHarness(t, star, person("ab", "ab@example.com", "ab-pass"), group(devsDN, "ab"), group(leadsDN, "ab"))
	if code, body := h.ldapLogin("a*", "star-pass"); code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", code, body)
	}
	if teams := h.ldap.teamsOf(h.user("star@example.com").ID); len(teams) != 0 {
		t.Fatalf("a* got ab's teams: %+v", teams)
	}
}

// Ceyda's #65 review: TLS is verified, for ldaps:// and for StartTLS.
func TestLDAPDirectoryTLS(t *testing.T) {
	serverTLS, roots := ldaptest.Certificate(t)
	service := ldaptest.Entry{DN: ldapServiceDN, Password: ldapServicePW, Attrs: map[string][]string{"objectClass": {"applicationProcess"}}}
	entries := []ldaptest.Entry{service, person("ada", "ada@example.com", "ada-pass")}
	box := testBox(t)
	auth := func(dirURL string, startTLS bool, trusted bool) error {
		t.Helper()
		d := LDAPDirectory{Box: box}
		if trusted {
			d.TLSConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		}
		sealed, err := d.SealBindPassword(ldapServicePW)
		if err != nil {
			t.Fatal(err)
		}
		s := LDAPSettings{URL: dirURL, StartTLS: startTLS, BindDN: ldapServiceDN, SealedBindPassword: sealed, UserBaseDN: ldapPeople}
		s.ApplyDefaults()
		_, err = d.Authenticate(context.Background(), s, "ada", "ada-pass")
		return err
	}

	ldaps := ldaptest.NewTLS(t, serverTLS, ldapServiceDN, entries...)
	if err := auth(ldaps.URL, false, true); err != nil {
		t.Errorf("ldaps with a trusted certificate: %v", err)
	}
	if err := auth(ldaps.URL, false, false); !errors.Is(err, ErrLDAPUnavailable) {
		t.Errorf("ldaps with an untrusted certificate: %v, want unavailable", err)
	}

	plain := ldaptest.New(t, ldapServiceDN, entries...)
	plain.StartTLSConfig = serverTLS
	if err := auth(plain.URL, true, true); err != nil {
		t.Errorf("StartTLS with a trusted certificate: %v", err)
	}
	if err := auth(plain.URL, true, false); !errors.Is(err, ErrLDAPUnavailable) {
		t.Errorf("StartTLS with an untrusted certificate: %v, want unavailable", err)
	}
	// Only the trusted run bound (the service account, then ada); the
	// untrusted one stopped at the handshake and sent no password.
	if binds := plain.Binds(); len(binds) != 2 {
		t.Errorf("binds over StartTLS = %v, want the trusted run's two only", binds)
	}

	noTLS := ldaptest.New(t, ldapServiceDN, entries...)
	if err := auth(noTLS.URL, true, true); !errors.Is(err, ErrLDAPUnavailable) {
		t.Errorf("StartTLS refused by the server: %v, want unavailable", err)
	}
	if n := len(noTLS.Binds()); n != 0 {
		t.Errorf("bound in clear after StartTLS failed: %v", noTLS.Binds())
	}
}

// Plain ldap:// sends every password in clear, so it needs start_tls,
// except on localhost, or outside prod (#65 review). It is checked before
// saving and again on every connection.
func TestLDAPCheckTransport(t *testing.T) {
	prod, dev := LDAPDirectory{}, LDAPDirectory{AllowPlaintext: true}
	for url, okInProd := range map[string]bool{
		"ldap://ldap.example.org":  false,
		"ldap://ldap:389":          false,
		"ldaps://ldap.example.org": true,
		"ldap://localhost:389":     true,
		"ldap://127.0.0.1:3389":    true,
		"ldap://[::1]:389":         true,
	} {
		s := LDAPSettings{URL: url}
		if err := prod.CheckTransport(s); (err == nil) != okInProd {
			t.Errorf("prod, %s: err %v, want ok %v", url, err, okInProd)
		}
		if err := dev.CheckTransport(s); err != nil {
			t.Errorf("dev, %s: %v", url, err)
		}
	}
	if err := prod.CheckTransport(LDAPSettings{URL: "ldap://ldap.example.org", StartTLS: true}); err != nil {
		t.Errorf("ldap:// with start_tls: %v", err)
	}

	// Settings saved in dev do not send passwords in clear in prod: the
	// connection refuses before dialling.
	d := LDAPDirectory{Box: testBox(t)}
	sealed, err := d.SealBindPassword(ldapServicePW)
	if err != nil {
		t.Fatal(err)
	}
	s := LDAPSettings{URL: "ldap://ldap.invalid:389", BindDN: ldapServiceDN, SealedBindPassword: sealed, UserBaseDN: ldapPeople}
	s.ApplyDefaults()
	_, err = d.Authenticate(context.Background(), s, "ada", "ada-pass")
	var inErr *InputError
	if !errors.Is(err, ErrLDAPUnavailable) || !errors.As(err, &inErr) || !strings.Contains(err.Error(), "travel in clear") {
		t.Errorf("plain ldap:// in prod at sign-in: %v, want unavailable for the transport rule", err)
	}
}
