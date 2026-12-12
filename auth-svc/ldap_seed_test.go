package authsvc

import (
	"bufio"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/git2-project/git2/internal/ldaptest"
)

// readSeedLDIF reads helpers/dev/ldap/seed.ldif: plain "attr: value" lines,
// entries separated by blank lines, "#" comments. That is all the seed
// uses; folded lines and base64 values are refused so the file stays that
// simple. OpenLDAP adds entryUUID itself; here it is made from the DN.
func readSeedLDIF(t *testing.T) []ldaptest.Entry {
	t.Helper()
	f, err := os.Open("../helpers/dev/ldap/seed.ldif")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []ldaptest.Entry
	var cur *ldaptest.Entry
	flush := func() {
		if cur != nil {
			cur.Attrs["entryUUID"] = []string{"seed-" + cur.DN}
			out = append(out, *cur)
			cur = nil
		}
	}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "#"):
			continue
		case strings.TrimSpace(line) == "":
			flush()
			continue
		case strings.HasPrefix(line, " "), strings.Contains(line, ":: "):
			t.Fatalf("seed.ldif:%d: folded lines and base64 values are not used in the seed", n)
		}
		attr, value, ok := strings.Cut(line, ": ")
		if !ok {
			t.Fatalf("seed.ldif:%d: not an attr: value line: %q", n, line)
		}
		if attr == "dn" {
			if cur != nil {
				t.Fatalf("seed.ldif:%d: dn without a blank line before it", n)
			}
			cur = &ldaptest.Entry{DN: value, Attrs: map[string][]string{}}
			continue
		}
		if cur == nil {
			t.Fatalf("seed.ldif:%d: attribute before any dn", n)
		}
		if attr == "userPassword" {
			cur.Password = value
			continue
		}
		cur.Attrs[attr] = append(cur.Attrs[attr], value)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	flush()
	return out
}

// The dev seed works with git2 as helpers/dev/ldap/README.md says, against
// the same code: a change that breaks the README's table fails here.
func TestLDAPDevSeed(t *testing.T) {
	var entries []ldaptest.Entry
	for _, e := range readSeedLDIF(t) {
		if e.DN == ldapServiceDN {
			if e.Password != ldapServicePW {
				t.Fatalf("the seed's service password is %q, the tests use %q", e.Password, ldapServicePW)
			}
			continue // the harness adds the service account itself
		}
		entries = append(entries, e)
	}
	h := newLDAPHarness(t, entries...)
	h.register("root@example.com", "root-admin")
	h.store.setRole("root@example.com", RoleAdmin)

	for _, c := range []struct {
		user, pass string
		want       int
	}{
		{"ada", "ada-pass", http.StatusOK},
		{"bob", "bob-pass", http.StatusOK},
		{"carol", "carol-pass", http.StatusOK},
		{"john.doe", "john-pass", http.StatusOK},
		{"nomail", "nomail-pass", http.StatusForbidden},
		{"root", "root-pass", http.StatusConflict},
		{"nobody", "x", http.StatusUnauthorized},
	} {
		if code, body := h.ldapLogin(c.user, c.pass); code != c.want {
			t.Errorf("%s: %d %s, want %d", c.user, code, body, c.want)
		}
	}

	// The harness maps devs → devs (member), devs and leads → leads (leads
	// as maintainer), as the README's two mappings do for leads.
	if m := h.ldap.teamsOf(h.user("ada@example.com").ID)[h.leads]; m.role != RoleMaintainer {
		t.Errorf("ada in leads: %+v, want maintainer", m)
	}
	if teams := h.ldap.teamsOf(h.user("carol@example.com").ID); len(teams) != 0 {
		t.Errorf("carol has teams: %+v", teams)
	}
	if u := h.user("john.doe@example.com"); u.Username != "john-doe" {
		t.Errorf("john.doe's username = %q, want john-doe", u.Username)
	}
	// cn=ops is a groupOfUniqueNames: the default settings do not read it.
	for _, f := range h.dir.Filters() {
		if strings.Contains(f, "groupOfUniqueNames") {
			t.Errorf("the default group filter reads groupOfUniqueNames: %s", f)
		}
	}
}
