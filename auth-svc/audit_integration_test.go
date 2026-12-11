package authsvc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPostgresAuditLog runs against TEST_POSTGRES_DSN: the filters, the
// order and paging, and that the table refuses UPDATE, DELETE and TRUNCATE.
func TestPostgresAuditLog(t *testing.T) {
	store, db := directoryDB(t, "au"+uuid.NewString()[:6])
	ctx := context.Background()
	// Rows of other tests (and of earlier runs: rows are never deleted) are
	// kept apart by an actor name of this run's own.
	actor := "audit-" + uuid.NewString()[:8]
	other := actor + "-other"
	actorID := uuid.New()

	start := time.Now().Add(-time.Second)
	for _, e := range []AuditEntry{
		{ActorID: actorID, ActorUsername: actor, Action: "team.create", ObjectType: "team", ObjectID: "t1", ObjectName: "one"},
		{ActorID: actorID, ActorUsername: actor, Action: "user.disable", ObjectType: "user", ObjectID: "u1", ObjectName: "bob",
			Details: map[string]any{"sessions_ended": false}, RequestID: "req-1", ClientIP: "192.0.2.1"},
		{ActorID: actorID, ActorUsername: actor, Action: "user.update", ObjectType: "user", ObjectID: "u1", ObjectName: "bob",
			Details: map[string]any{"role": map[string]any{"from": "user", "to": "admin"}}},
		{ActorUsername: other, Action: "user.create", ObjectType: "user", ObjectID: "u2"},
	} {
		if err := store.RecordAudit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordAudit(ctx, AuditEntry{ActorUsername: actor, Action: "Not An Action", ObjectType: "x"}); err == nil {
		t.Fatal("a malformed action was recorded")
	}

	list := func(q AuditQuery) []AuditEntry {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 50
		}
		es, err := store.ListAudit(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return es
	}
	mine := list(AuditQuery{Actor: actor})
	if len(mine) != 3 || mine[0].Action != "user.update" || mine[2].Action != "team.create" {
		t.Fatalf("by actor, newest first = %+v", mine)
	}
	if e := mine[1]; e.ActorID != actorID || e.Details["sessions_ended"] != false || e.RequestID != "req-1" || e.ClientIP != "192.0.2.1" || e.At.Before(start) {
		t.Fatalf("entry = %+v", e)
	}
	if role, _ := mine[0].Details["role"].(map[string]any); role["to"] != "admin" {
		t.Fatalf("details = %+v", mine[0].Details)
	}
	if got := list(AuditQuery{Actor: actor, Action: "user."}); len(got) != 2 {
		t.Fatalf("action prefix = %d entries", len(got))
	}
	if got := list(AuditQuery{Actor: actor, Action: "user"}); len(got) != 0 {
		t.Fatalf("exact action %q matched %d", "user", len(got))
	}
	if got := list(AuditQuery{Actor: actor, ObjectType: "user", ObjectID: "u1"}); len(got) != 2 {
		t.Fatalf("by object = %d entries", len(got))
	}
	if got := list(AuditQuery{Actor: actor, From: time.Now().Add(time.Hour)}); len(got) != 0 {
		t.Fatalf("from the future = %d entries", len(got))
	}
	if got := list(AuditQuery{Actor: actor, To: start}); len(got) != 0 {
		t.Fatalf("to before the start = %d entries", len(got))
	}
	if got := list(AuditQuery{Actor: other}); len(got) != 1 || got[0].ActorID.String() != uuid.Nil.String() {
		t.Fatalf("an entry without an actor id = %+v", got)
	}
	page := list(AuditQuery{Actor: actor, Limit: 2})
	rest := list(AuditQuery{Actor: actor, Before: page[1].ID})
	if len(page) != 2 || len(rest) != 1 || rest[0].Action != "team.create" {
		t.Fatalf("paging = %+v then %+v", page, rest)
	}

	// Append-only, whoever asks.
	for name, sql := range map[string]string{
		"update":   `UPDATE auth_svc.audit_log SET action = 'user.enable' WHERE actor_username = '` + actor + `'`,
		"delete":   `DELETE FROM auth_svc.audit_log WHERE actor_username = '` + actor + `'`,
		"truncate": `TRUNCATE auth_svc.audit_log`,
	} {
		if _, err := db.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err %v, want the append-only refusal", name, err)
		}
	}
	if got := list(AuditQuery{Actor: actor}); len(got) != 3 || got[0].Action != "user.update" {
		t.Fatalf("the log changed: %+v", got)
	}
}
