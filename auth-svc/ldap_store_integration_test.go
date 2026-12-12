package authsvc

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/git2-project/git2/internal/database"
	"github.com/google/uuid"
)

// TestPostgresLDAP runs against a real database with the migrations
// applied. It is skipped unless TEST_POSTGRES_DSN is set. The settings are
// one row per instance, so this test removes any that exist.
func TestPostgresLDAP(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := database.NewPostgresPool(ctx, dsn, 2)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(db.Close)
	store := NewPostgresStore(db)
	_ = store.DeleteLDAPSettings(ctx)
	t.Cleanup(func() { _ = store.DeleteLDAPSettings(ctx) })

	newUser := func() User {
		t.Helper()
		suffix := uuid.NewString()[:8]
		u, err := store.Create(ctx, User{Email: "ldap-" + suffix + "@example.com", Username: "ldap-" + suffix, PasswordHash: "x", IsActive: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = db.Exec(ctx, `DELETE FROM auth_svc.ldap_identities WHERE user_id = $1`, u.ID)
			_, _ = db.Exec(ctx, `DELETE FROM auth_svc.team_members WHERE user_id = $1`, u.ID)
			_, _ = db.Exec(ctx, `DELETE FROM auth_svc.users WHERE id = $1`, u.ID)
		})
		return u
	}
	newTeam := func() Team {
		t.Helper()
		tm, err := store.CreateTeam(ctx, "ldap-"+uuid.NewString()[:8], "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteTeam(ctx, tm.ID) })
		return tm
	}

	// Settings: one row, the password kept when not sent.
	if _, err := store.GetLDAPSettings(ctx); !errors.Is(err, ErrLDAPNotConfigured) {
		t.Fatalf("get before put: %v", err)
	}
	in := LDAPSettings{URL: "ldap://ldap.example.org", BindDN: "cn=git2,dc=example,dc=org", SealedBindPassword: []byte("sealed-1"),
		UserBaseDN: "ou=people,dc=example,dc=org", GroupBaseDN: "ou=groups,dc=example,dc=org", Enabled: true}
	in.ApplyDefaults()
	first, err := store.PutLDAPSettings(ctx, in)
	if err != nil || string(first.SealedBindPassword) != "sealed-1" || first.IDAttribute != "entryUUID" {
		t.Fatalf("put: %+v, %v", first, err)
	}
	in.SealedBindPassword, in.URL = nil, "ldaps://ldap.example.org"
	second, err := store.PutLDAPSettings(ctx, in)
	if err != nil || string(second.SealedBindPassword) != "sealed-1" || second.URL != in.URL || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("put again: %+v, %v", second, err)
	}
	var rows int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM auth_svc.ldap_settings`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("%d settings rows", rows)
	}
	if _, err := db.Exec(ctx, `INSERT INTO auth_svc.ldap_settings (id, url, bind_dn, bind_password_sealed, user_base_dn, user_filter,
		username_attribute, email_attribute, id_attribute, group_filter, group_member_attribute)
		VALUES (FALSE, 'ldap://x', 'cn=x', 'x', 'dc=x', '(x=*)', 'uid', 'mail', 'entryUUID', '(x=*)', 'member')`); err == nil {
		t.Fatal("a second settings row was stored")
	}

	// Identities: one entry per user, one user per entry.
	ada, bob := newUser(), newUser()
	if err := store.LinkLDAPIdentity(ctx, "uuid-ada", ada.ID, "uid=ada,dc=example,dc=org"); err != nil {
		t.Fatal(err)
	}
	if err := store.LinkLDAPIdentity(ctx, "uuid-ada", bob.ID, "uid=ada,dc=example,dc=org"); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("entry linked twice: %v", err)
	}
	if err := store.LinkLDAPIdentity(ctx, "uuid-other", ada.ID, "uid=other,dc=example,dc=org"); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("user linked twice: %v", err)
	}
	if u, err := store.FindUserByLDAPSubject(ctx, "uuid-ada"); err != nil || u.ID != ada.ID {
		t.Fatalf("find: %+v, %v", u, err)
	}
	// With links, id_attribute is fixed; everything else still changes.
	locked := in
	locked.IDAttribute = "objectGUID"
	if _, err := store.PutLDAPSettings(ctx, locked); !errors.Is(err, ErrLDAPIDAttributeLocked) {
		t.Fatalf("id_attribute change with links: %v, want ErrLDAPIDAttributeLocked", err)
	}
	if got, _ := store.GetLDAPSettings(ctx); got.IDAttribute != "entryUUID" {
		t.Fatalf("id_attribute = %q after a refused change", got.IDAttribute)
	}
	in.Enabled = false
	if got, err := store.PutLDAPSettings(ctx, in); err != nil || got.Enabled {
		t.Fatalf("disable with links: %+v, %v", got, err)
	}
	in.Enabled = true
	if _, err := store.PutLDAPSettings(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := store.TouchLDAPIdentity(ctx, "uuid-ada", "uid=ada,ou=moved,dc=example,dc=org"); err != nil {
		t.Fatal(err)
	}
	suffix := uuid.NewString()[:8]
	carl, err := store.CreateUserWithLDAPIdentity(ctx, User{Email: "carl-" + suffix + "@example.com", Username: "carl-" + suffix, IsActive: true, Role: RoleUser}, "uuid-carl-"+suffix, "uid=carl,dc=example,dc=org")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM auth_svc.ldap_identities WHERE user_id = $1`, carl.ID)
		_, _ = db.Exec(ctx, `DELETE FROM auth_svc.team_members WHERE user_id = $1`, carl.ID)
		_, _ = db.Exec(ctx, `DELETE FROM auth_svc.users WHERE id = $1`, carl.ID)
	})
	if _, err := store.CreateUserWithLDAPIdentity(ctx, User{Email: "dup-" + suffix + "@example.com", Username: "dup-" + suffix, IsActive: true, Role: RoleUser}, "uuid-carl-"+suffix, "x=y"); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("create with a linked entry: %v", err)
	}
	if _, err := store.FindByEmail(ctx, "dup-"+suffix+"@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the user of a failed link was kept")
	}

	// Mappings.
	devs, leads, manual := newTeam(), newTeam(), newTeam()
	devsDN, leadsDN := "cn=devs,ou=groups,dc=example,dc=org", "cn=leads,ou=groups,dc=example,dc=org"
	for _, m := range []LDAPGroupMapping{
		{GroupDN: devsDN, TeamID: devs.ID, Role: RoleMember},
		{GroupDN: devsDN, TeamID: leads.ID, Role: RoleMember},
		{GroupDN: leadsDN, TeamID: leads.ID, Role: RoleMaintainer},
	} {
		if created, err := store.CreateLDAPGroupMapping(ctx, m); err != nil || created.TeamName == "" {
			t.Fatalf("create mapping: %+v, %v", created, err)
		}
	}
	if _, err := store.CreateLDAPGroupMapping(ctx, LDAPGroupMapping{GroupDN: devsDN, TeamID: devs.ID, Role: RoleMaintainer}); !errors.Is(err, ErrMappingExists) {
		t.Fatalf("duplicate mapping: %v", err)
	}
	if _, err := store.CreateLDAPGroupMapping(ctx, LDAPGroupMapping{GroupDN: devsDN, TeamID: uuid.New(), Role: RoleMember}); !errors.Is(err, ErrTeamNotFound) {
		t.Fatalf("unknown team: %v", err)
	}

	roleIn := func(team Team, u User) (Role, bool, bool) {
		t.Helper()
		var role Role
		var fromLDAP bool
		err := db.QueryRow(ctx, `SELECT role, from_ldap FROM auth_svc.team_members WHERE team_id = $1 AND user_id = $2`, team.ID, u.ID).Scan(&role, &fromLDAP)
		if err != nil {
			return "", false, false
		}
		return role, fromLDAP, true
	}

	// FR-24: devs and leads → devs member, leads maintainer.
	if _, _, err := store.PutTeamMember(ctx, manual.ID, ada.ID, RoleMember); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncLDAPTeams(ctx, ada.ID, []string{devsDN, leadsDN}, true); err != nil {
		t.Fatal(err)
	}
	if r, from, ok := roleIn(devs, ada); !ok || r != RoleMember || !from {
		t.Fatalf("devs: %s %v %v", r, from, ok)
	}
	if r, _, _ := roleIn(leads, ada); r != RoleMaintainer {
		t.Fatalf("leads: %s, want maintainer", r)
	}
	// The member list says which memberships the sync keeps.
	if ms, err := store.ListTeamMembers(ctx, leads.ID, "", 10); err != nil || len(ms) != 1 || !ms[0].FromLDAP {
		t.Fatalf("leads members = %+v, %v; want ada from LDAP", ms, err)
	}
	// A partial group list (only devs was read) removes and lowers nothing.
	if err := store.SyncLDAPTeams(ctx, ada.ID, []string{devsDN}, false); err != nil {
		t.Fatal(err)
	}
	if r, from, ok := roleIn(leads, ada); !ok || r != RoleMaintainer || !from {
		t.Fatalf("leads after a partial list: %s %v %v, want maintainer from LDAP", r, from, ok)
	}
	// The role follows the mappings (ON CONFLICT DO UPDATE): out of leads,
	// still in devs, so leads drops to member through devs' mapping; back
	// in leads, it is maintainer again.
	if err := store.SyncLDAPTeams(ctx, ada.ID, []string{devsDN}, true); err != nil {
		t.Fatal(err)
	}
	if r, from, ok := roleIn(leads, ada); !ok || r != RoleMember || !from {
		t.Fatalf("leads after leaving the leads group: %s %v %v, want member", r, from, ok)
	}
	if err := store.SyncLDAPTeams(ctx, ada.ID, []string{devsDN, leadsDN}, true); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := roleIn(leads, ada); r != RoleMaintainer {
		t.Fatalf("leads after joining again: %s, want maintainer", r)
	}
	// An admin changes the devs membership: it is the admin's from now on.
	if _, _, err := store.PutTeamMember(ctx, devs.ID, ada.ID, RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if _, from, _ := roleIn(devs, ada); from {
		t.Fatal("PutTeamMember kept from_ldap")
	}

	// Ada leaves both groups.
	if err := store.SyncLDAPTeams(ctx, ada.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := roleIn(leads, ada); ok {
		t.Fatal("still in leads")
	}
	if r, _, ok := roleIn(devs, ada); !ok || r != RoleMaintainer {
		t.Fatalf("the admin's devs membership changed: %s %v", r, ok)
	}
	if _, _, ok := roleIn(manual, ada); !ok {
		t.Fatal("the admin's other membership was removed")
	}

	// Deleting the team deletes its mappings; deleting the settings
	// deletes the identities, never the users.
	if err := store.DeleteTeam(ctx, leads.ID); err != nil {
		t.Fatal(err)
	}
	ms, err := store.ListLDAPGroupMappings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.TeamID == leads.ID {
			t.Fatal("a mapping outlived its team")
		}
		if m.TeamID == devs.ID {
			if err := store.DeleteLDAPGroupMapping(ctx, m.ID); err != nil {
				t.Fatal(err)
			}
			if err := store.DeleteLDAPGroupMapping(ctx, m.ID); !errors.Is(err, ErrMappingNotFound) {
				t.Fatalf("delete twice: %v", err)
			}
		}
	}
	if err := store.DeleteLDAPSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindUserByLDAPSubject(ctx, "uuid-ada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("identity outlived the settings: %v", err)
	}
	if _, err := store.FindByID(ctx, ada.ID); err != nil {
		t.Fatalf("user deleted with the settings: %v", err)
	}
	if err := store.LinkLDAPIdentity(ctx, "uuid-ada", ada.ID, "x=y"); !errors.Is(err, ErrLDAPNotConfigured) {
		t.Fatalf("link without settings: %v", err)
	}
}
