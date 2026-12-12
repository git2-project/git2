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
	"github.com/google/uuid"
)

// The memStore's AuditStore side, with ListAudit's rules: newest first, the
// filters of AuditQuery, ids below Before.

func (s *memStore) RecordAudit(_ context.Context, e authsvc.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auditFail != nil {
		return s.auditFail
	}
	e.ID = int64(len(s.audit) + 1)
	if e.At.IsZero() {
		e.At = time.Now()
	}
	s.audit = append(s.audit, e)
	return nil
}

func (s *memStore) ListAudit(_ context.Context, q authsvc.AuditQuery) ([]authsvc.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	var out []authsvc.AuditEntry
	for i := len(s.audit) - 1; i >= 0 && len(out) < q.Limit; i-- {
		e := s.audit[i]
		switch {
		case q.Actor != "" && e.ActorUsername != q.Actor,
			strings.HasSuffix(q.Action, ".") && !strings.HasPrefix(e.Action, q.Action),
			q.Action != "" && !strings.HasSuffix(q.Action, ".") && e.Action != q.Action,
			q.ObjectType != "" && e.ObjectType != q.ObjectType,
			q.ObjectID != "" && e.ObjectID != q.ObjectID,
			!q.From.IsZero() && e.At.Before(q.From),
			!q.To.IsZero() && !e.At.Before(q.To),
			q.Before > 0 && e.ID >= q.Before:
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// actions lists the recorded actions, oldest first.
func (h *harness) actions() []string {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	var out []string
	for _, e := range h.store.audit {
		out = append(out, e.Action)
	}
	return out
}

func (h *harness) lastAudit() authsvc.AuditEntry {
	h.t.Helper()
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.audit) == 0 {
		h.t.Fatal("nothing audited")
	}
	return h.store.audit[len(h.store.audit)-1]
}

// FR-68: every admin action is recorded, with the actor, the object and
// what changed.
func TestAuditRecordsUserActions(t *testing.T) {
	h := newHarness(t)
	rec := h.do(http.MethodPost, "/api/admin/users", h.adminToken, map[string]any{"email": "bob@example.com", "username": "bob", "password": "secret-pass"})
	bob := decode[AdminUser](t, rec)
	e := h.lastAudit()
	if e.Action != "user.create" || e.ActorID != h.admin.ID || e.ActorUsername != "root" || e.ObjectType != "user" ||
		e.ObjectID != bob.ID.String() || e.ObjectName != "bob" || e.Details["email"] != "bob@example.com" {
		t.Fatalf("create = %+v", e)
	}
	if strings.Contains(e.RequestID+e.ClientIP, "secret") || e.Details["password"] != nil {
		t.Fatalf("the password reached the audit log: %+v", e)
	}

	path := "/api/admin/users/" + bob.ID.String()
	h.do(http.MethodPatch, path, h.adminToken, map[string]any{"role": "admin", "email": "bob@corp.example"})
	e = h.lastAudit()
	role, _ := e.Details["role"].(map[string]any)
	email, _ := e.Details["email"].(map[string]any)
	if e.Action != "user.update" || role["from"] != authsvc.RoleUser || role["to"] != authsvc.RoleAdmin ||
		email["from"] != "bob@example.com" || email["to"] != "bob@corp.example" {
		t.Fatalf("update = %+v", e)
	}

	h.do(http.MethodPatch, path, h.adminToken, map[string]any{"is_active": false})
	if e = h.lastAudit(); e.Action != "user.disable" || e.ObjectName != "bob" {
		t.Fatalf("disable = %+v", e)
	}
	h.do(http.MethodPatch, path, h.adminToken, map[string]any{"is_active": true})
	if e = h.lastAudit(); e.Action != "user.enable" {
		t.Fatalf("enable = %+v", e)
	}

	// Nothing changed, or the request was refused: no entry.
	n := len(h.actions())
	h.do(http.MethodPatch, path, h.adminToken, map[string]any{"is_active": true, "role": "admin"})
	h.do(http.MethodPatch, path, h.adminToken, map[string]any{"role": "superuser"})
	h.do(http.MethodPatch, "/api/admin/users/"+h.admin.ID.String(), h.adminToken, map[string]any{"is_active": false})
	h.do(http.MethodPost, "/api/admin/users", h.adminToken, map[string]any{"email": "bob@corp.example", "username": "bob2", "password": "secret-pass"})
	if got := h.actions(); len(got) != n {
		t.Fatalf("no-ops and refusals were audited: %v", got[n:])
	}
}

func TestAuditRecordsTeamActions(t *testing.T) {
	h := newHarness(t)
	ada := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	team := decode[Team](t, h.do(http.MethodPost, "/api/admin/teams", h.adminToken, map[string]any{"name": "backend"}))
	tp := "/api/admin/teams/" + team.ID.String()
	h.do(http.MethodPatch, tp, h.adminToken, map[string]any{"name": "platform"})
	h.do(http.MethodPut, tp+"/members/"+ada.ID.String(), h.adminToken, map[string]any{"role": "maintainer"})
	h.do(http.MethodDelete, tp+"/members/"+ada.ID.String(), h.adminToken, nil)
	h.do(http.MethodDelete, tp, h.adminToken, nil)

	want := []string{"team.create", "team.update", "team.member_put", "team.member_remove", "team.delete"}
	if got := h.actions(); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	h.store.mu.Lock()
	put, del := h.store.audit[2], h.store.audit[4]
	upd := h.store.audit[1]
	h.store.mu.Unlock()
	if put.ObjectName != "platform" || put.Details["username"] != "ada" || put.Details["role"] != authsvc.RoleMaintainer || put.Details["added"] != true {
		t.Fatalf("member put = %+v", put)
	}
	if name, _ := upd.Details["name"].(map[string]any); name["from"] != "backend" || name["to"] != "platform" {
		t.Fatalf("update = %+v", upd)
	}
	if del.ObjectName != "platform" || del.ObjectID != team.ID.String() {
		t.Fatalf("delete = %+v", del)
	}
}

// A client secret never reaches the log: a new one is "changed".
func TestAuditRecordsOIDCProviderActionsWithoutSecrets(t *testing.T) {
	h := newHarness(t)
	issuer := fakeIssuer(t, "", true)
	p := decode[OIDCProvider](t, h.do(http.MethodPost, "/api/admin/oidc-providers", h.adminToken, providerBody("company", issuer.URL)))
	pp := "/api/admin/oidc-providers/" + p.ID.String()
	h.do(http.MethodPatch, pp, h.adminToken, map[string]any{"client_secret": "rotated-secret", "enabled": false})
	h.do(http.MethodDelete, pp, h.adminToken, nil)

	if got := h.actions(); !slices.Equal(got, []string{"oidc_provider.create", "oidc_provider.update", "oidc_provider.delete"}) {
		t.Fatalf("actions = %v", got)
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	upd := h.store.audit[1]
	if upd.Details["client_secret"] != "changed" || upd.ObjectName != "company" {
		t.Fatalf("update = %+v", upd)
	}
	for _, e := range h.store.audit {
		for k, v := range e.Details {
			if s, ok := v.(string); ok && (strings.Contains(s, "s3cret-client") || strings.Contains(s, "rotated-secret")) {
				t.Fatalf("a client secret is in %s's %s", e.Action, k)
			}
		}
	}
}

// The action has happened when the entry is written, so a failed write
// does not fail the request (it is logged in full instead).
func TestAuditWriteFailureDoesNotFailTheRequest(t *testing.T) {
	h := newHarness(t)
	h.store.mu.Lock()
	h.store.auditFail = errors.New("connection refused")
	h.store.mu.Unlock()
	if rec := h.do(http.MethodPost, "/api/admin/teams", h.adminToken, map[string]any{"name": "backend"}); rec.Code != http.StatusCreated {
		t.Fatalf("create team with the audit log down: %d", rec.Code)
	}
}

func TestListAuditLog(t *testing.T) {
	h := newHarness(t)
	ada := h.addUser("ada@example.com", "ada", authsvc.RoleAdmin)
	adaToken := h.token(ada.ID)
	for _, name := range []string{"one", "two", "three"} {
		h.do(http.MethodPost, "/api/admin/teams", h.adminToken, map[string]any{"name": name})
	}
	h.do(http.MethodPost, "/api/admin/users", adaToken, map[string]any{"email": "bob@example.com", "username": "bob", "password": "secret-pass"})

	list := func(query string) AuditPage {
		t.Helper()
		rec := h.do(http.MethodGet, "/api/admin/audit-log"+query, h.adminToken, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", query, rec.Code, rec.Body)
		}
		return decode[AuditPage](t, rec)
	}
	actionsOf := func(p AuditPage) []string {
		var out []string
		for _, e := range p.Entries {
			out = append(out, e.Action+":"+e.ObjectName)
		}
		return out
	}

	if got := actionsOf(list("")); !slices.Equal(got, []string{"user.create:bob", "team.create:three", "team.create:two", "team.create:one"}) {
		t.Fatalf("all, newest first = %v", got)
	}
	if got := actionsOf(list("?actor=ada")); !slices.Equal(got, []string{"user.create:bob"}) {
		t.Fatalf("by actor = %v", got)
	}
	if got := actionsOf(list("?action=team.")); len(got) != 3 {
		t.Fatalf("by action prefix = %v", got)
	}
	if got := list("?action=team.create&actor=ada"); len(got.Entries) != 0 {
		t.Fatalf("exact action and actor = %v", actionsOf(got))
	}
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if got := list("?from=" + future); len(got.Entries) != 0 {
		t.Fatalf("from the future = %v", actionsOf(got))
	}

	// Paging: two at a time, then the rest.
	first := list("?page_size=2")
	if len(first.Entries) != 2 || first.NextPageToken == "" {
		t.Fatalf("first page = %+v", first)
	}
	second := list("?page_size=2&page_token=" + first.NextPageToken)
	if got := actionsOf(second); !slices.Equal(got, []string{"team.create:two", "team.create:one"}) || second.NextPageToken != "" {
		t.Fatalf("second page = %v, token %q", got, second.NextPageToken)
	}
	if e := first.Entries[0]; e.ActorID == nil || *e.ActorID != ada.ID || e.ActorUsername != "ada" || e.ID == "" {
		t.Fatalf("entry = %+v", e)
	}

	for _, bad := range []string{"?action=Team.Create", "?action=team", "?from=yesterday", "?page_size=0", "?page_size=500", "?page_token=nope"} {
		if rec := h.do(http.MethodGet, "/api/admin/audit-log"+bad, h.adminToken, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: %d, want 400", bad, rec.Code)
		}
	}
}

// FR-68: immutable. There is no route that writes to the log, and only
// admins read it.
func TestAuditLogIsReadOnlyAndForAdmins(t *testing.T) {
	h := newHarness(t)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if rec := h.do(m, "/api/admin/audit-log", h.adminToken, map[string]any{}); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /audit-log: %d, want 405", m, rec.Code)
		}
	}
	user := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	if rec := h.do(http.MethodGet, "/api/admin/audit-log", h.token(user.ID), nil); rec.Code != http.StatusForbidden {
		t.Errorf("as a user: %d, want 403", rec.Code)
	}
	if rec := h.do(http.MethodGet, "/api/admin/audit-log/"+uuid.NewString(), h.adminToken, nil); rec.Code != http.StatusNotFound {
		t.Errorf("an entry by id: %d, want 404 (no such route)", rec.Code)
	}
}

func TestListAuditLogDatabaseFault(t *testing.T) {
	h := newHarness(t)
	h.store.mu.Lock()
	h.store.fail = errors.New("connection refused")
	h.store.mu.Unlock()
	// RequirePermission reads the user first, so a fault there is 503 too.
	if rec := h.do(http.MethodGet, "/api/admin/audit-log", h.adminToken, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

// #100 review: a PUT with the member's current role is not a change, and
// the retry of a partial disable is recorded when it finishes the job.
func TestAuditNoOpMemberPutAndDisableRetry(t *testing.T) {
	h := newHarness(t)
	ada := h.addUser("ada@example.com", "ada", authsvc.RoleUser)
	team := decode[Team](t, h.do(http.MethodPost, "/api/admin/teams", h.adminToken, map[string]any{"name": "backend"}))
	mp := "/api/admin/teams/" + team.ID.String() + "/members/" + ada.ID.String()
	h.do(http.MethodPut, mp, h.adminToken, map[string]any{"role": "member"})
	n := len(h.actions())
	h.do(http.MethodPut, mp, h.adminToken, map[string]any{"role": "member"})
	if got := h.actions(); len(got) != n {
		t.Fatalf("the same role again was audited: %v", got[n:])
	}
	h.do(http.MethodPut, mp, h.adminToken, map[string]any{"role": "maintainer"})
	if e := h.lastAudit(); e.Action != "team.member_put" {
		t.Fatalf("role change = %+v", e)
	} else if role, _ := e.Details["role"].(map[string]any); role["from"] != authsvc.RoleMember || role["to"] != authsvc.RoleMaintainer {
		t.Fatalf("role change details = %+v", e.Details)
	}

	// A partial disable, as when Redis was down, then the retry.
	up := "/api/admin/users/" + ada.ID.String()
	h.store.mu.Lock()
	h.store.audit = append(h.store.audit, authsvc.AuditEntry{
		ID: int64(len(h.store.audit) + 1), Action: "user.disable", ObjectType: "user", ObjectID: ada.ID.String(),
		ObjectName: "ada", Details: map[string]any{"sessions_ended": false},
	})
	h.store.users[h.store.index(ada.ID)].IsActive = false
	h.store.mu.Unlock()
	if rec := h.do(http.MethodPatch, up, h.adminToken, map[string]any{"is_active": false}); rec.Code != http.StatusOK {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if e := h.lastAudit(); e.Action != "user.disable" || e.Details["sessions_ended"] != true {
		t.Fatalf("retry entry = %+v", e)
	}
	// Once finished, another disable is a no-op again.
	n = len(h.actions())
	h.do(http.MethodPatch, up, h.adminToken, map[string]any{"is_active": false})
	if len(h.actions()) != n {
		t.Fatal("a disable of a finished, disabled account was audited")
	}
}

// LDAP's admin actions (#65) are recorded too, never with the bind password.
func TestAuditRecordsLDAPActions(t *testing.T) {
	h := newHarness(t)
	dir := testDirectory(t)
	h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, ldapBody(dir.URL))
	b := ldapBody(dir.URL)
	delete(b, "bind_password")
	b["enabled"] = false
	h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b)
	h.do(http.MethodPut, "/api/admin/ldap", h.adminToken, b) // the same again: no change
	team := decode[Team](t, h.do(http.MethodPost, "/api/admin/teams", h.adminToken, map[string]any{"name": "devs"}))
	m := decode[LDAPGroupMapping](t, h.do(http.MethodPost, "/api/admin/ldap/group-mappings", h.adminToken,
		map[string]any{"group_dn": "cn=devs,ou=groups,dc=example,dc=org", "team_id": team.ID, "role": "maintainer"}))
	h.do(http.MethodDelete, "/api/admin/ldap/group-mappings/"+m.ID.String(), h.adminToken, nil)
	h.do(http.MethodDelete, "/api/admin/ldap", h.adminToken, nil)

	want := []string{"ldap.settings_create", "ldap.settings_update", "team.create", "ldap.mapping_create", "ldap.mapping_delete", "ldap.settings_delete"}
	if got := h.actions(); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	create, update, del := h.store.audit[0], h.store.audit[1], h.store.audit[4]
	if create.Details["bind_password"] != "changed" || create.Details["url"] != dir.URL || create.ObjectName != dir.URL {
		t.Fatalf("create = %+v", create)
	}
	if enabled, _ := update.Details["enabled"].(map[string]any); enabled["from"] != true || enabled["to"] != false || len(update.Details) != 1 {
		t.Fatalf("update = %+v, want only enabled", update.Details)
	}
	if del.ObjectName != "cn=devs,ou=groups,dc=example,dc=org" || del.Details["team"] != "devs" {
		t.Fatalf("mapping delete = %+v", del)
	}
	for _, e := range h.store.audit {
		for k, v := range e.Details {
			if s, ok := v.(string); ok && strings.Contains(s, testServicePW) {
				t.Fatalf("the bind password is in %s's %s", e.Action, k)
			}
		}
	}
}
