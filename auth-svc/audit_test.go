package authsvc

import (
	"context"
	"net/http"
	"testing"
)

func (s *memStore) RecordAudit(_ context.Context, e AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID = int64(len(s.audit) + 1)
	s.audit = append(s.audit, e)
	return nil
}

func (s *memStore) ListAudit(context.Context, AuditQuery) ([]AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]AuditEntry(nil), s.audit...), nil
}

// The first admin's creation is the first entry of the log, made by the new
// admin.
func TestSetupAdminIsAudited(t *testing.T) {
	h := newHarness(t)
	if _, err := PrepareSetup(context.Background(), h.store, fixedSetupToken); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodPost, "/api/setup/admin", "", setupBody("wrong-token-wrong-token-wrong-token", "root@example.com", "root")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/setup/admin", "", setupBody(fixedSetupToken, "root@example.com", "root")); rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.audit) != 1 {
		t.Fatalf("%d entries, want 1 (a refused setup is not an action)", len(h.store.audit))
	}
	e := h.store.audit[0]
	if e.Action != "setup.first_admin" || e.ActorUsername != "root" || e.ObjectName != "root" || e.ActorID.String() != e.ObjectID ||
		e.Details["email"] != "root@example.com" || e.ClientIP == "" {
		t.Fatalf("entry = %+v", e)
	}
	for k := range e.Details {
		if k != "email" {
			t.Fatalf("unexpected detail %q (no token or password)", k)
		}
	}
}

func TestCheckAuditAction(t *testing.T) {
	for in, ok := range map[string]bool{
		"": true, "user.disable": true, "team.member_put": true, "user.": true, "oidc_provider.": true,
		"user": false, "User.Disable": false, ".": false, "user..": false, "user.disable.": true, "user%": false, "user._": false,
	} {
		if err := CheckAuditAction(in); (err == nil) != ok {
			t.Errorf("CheckAuditAction(%q) = %v, want ok %v", in, err, ok)
		}
	}
}

func TestAuditPageToken(t *testing.T) {
	if id, err := ParseAuditPageToken(AuditPageToken(42)); err != nil || id != 42 {
		t.Fatalf("round trip = %d, %v", id, err)
	}
	for _, bad := range []string{"", "nope", AuditPageToken(0), "YTEuLTE"} {
		if _, err := ParseAuditPageToken(bad); err == nil {
			t.Errorf("ParseAuditPageToken(%q) accepted", bad)
		}
	}
}
