package authsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// TestPostgresInstanceSettings runs against TEST_POSTGRES_DSN: defaults
// without a row, a write, and an update of the same row.
func TestPostgresInstanceSettings(t *testing.T) {
	store, db := directoryDB(t, "is"+uuid.NewString()[:6])
	ctx := context.Background()
	if _, err := db.Exec(ctx, `DELETE FROM auth_svc.instance_settings`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM auth_svc.instance_settings`) })

	if s, meta, err := store.GetInstanceSettings(ctx); err != nil || s.Name != DefaultInstanceName || !meta.UpdatedAt.IsZero() {
		t.Fatalf("defaults = %+v %+v %v", s, meta, err)
	}
	by := uuid.New()
	if _, meta, err := store.PutInstanceSettings(ctx, InstanceSettings{Name: "Acme Git"}, by); err != nil || meta.UpdatedAt.IsZero() {
		t.Fatalf("put = %+v, %v", meta, err)
	}
	if _, _, err := store.PutInstanceSettings(ctx, InstanceSettings{Name: "Acme"}, by); err != nil {
		t.Fatal(err)
	}
	s, meta, err := store.GetInstanceSettings(ctx)
	if err != nil || s.Name != "Acme" || meta.UpdatedBy != by {
		t.Fatalf("get = %+v %+v %v", s, meta, err)
	}
	var rows int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM auth_svc.instance_settings`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("%d rows, want one per section", rows)
	}
	if _, err := db.Exec(ctx, `INSERT INTO auth_svc.instance_settings (section, value) VALUES ('nope', '{}')`); err == nil {
		t.Fatal("an unknown section was stored")
	}
}
