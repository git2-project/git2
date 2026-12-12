package authsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/git2-project/git2/internal/database"
	"github.com/google/uuid"
)

// TestPostgresPATs runs against a real database with the migrations applied.
// It is skipped unless TEST_POSTGRES_DSN is set.
func TestPostgresPATs(t *testing.T) {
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

	newUser := func(role Role) User {
		t.Helper()
		suffix := uuid.NewString()[:8]
		u, err := store.Create(ctx, User{Email: "pat-" + suffix + "@example.com", Username: "pat-" + suffix, PasswordHash: "x", IsActive: true, Role: role})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM auth_svc.users WHERE id = $1`, u.ID) })
		return u
	}
	newToken := func(u User, name string, scopes []Scope, expires *time.Time) (string, PAT) {
		t.Helper()
		tok, err := generatePAT()
		if err != nil {
			t.Fatal(err)
		}
		p, err := store.CreatePAT(ctx, NewPAT{UserID: u.ID, Name: name, Hash: HashPAT(tok), Prefix: tok[:patShownLen], Scopes: scopes, ExpiresAt: expires})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return tok, p
	}

	// An admin stays active, so disabling the user below is not refused as
	// the last admin.
	newUser(RoleAdmin)
	ada, bob := newUser(RoleUser), newUser(RoleUser)

	// At most MaxPATsPerUser tokens per user.
	capped := newUser(RoleUser)
	for i := range MaxPATsPerUser {
		newToken(capped, fmt.Sprintf("t%d", i), []Scope{ScopeRead}, nil)
	}
	if _, err := store.CreatePAT(ctx, NewPAT{UserID: capped.ID, Name: "one more", Hash: HashPAT("one-more"), Prefix: "x", Scopes: []Scope{ScopeRead}}); !errors.Is(err, ErrPATLimit) {
		t.Errorf("token over the cap: err %v, want ErrPATLimit", err)
	}

	tok, created := newToken(ada, "laptop", []Scope{ScopeRead, ScopeWrite}, nil)
	if created.Name != "laptop" || !slices.Equal(created.Scopes, []Scope{ScopeRead, ScopeWrite}) || created.LastUsedAt != nil {
		t.Fatalf("created = %+v", created)
	}
	if _, err := store.CreatePAT(ctx, NewPAT{UserID: ada.ID, Name: "laptop", Hash: HashPAT("other"), Prefix: "x", Scopes: []Scope{ScopeRead}}); !errors.Is(err, ErrPATNameTaken) {
		t.Fatalf("same name: err = %v, want ErrPATNameTaken", err)
	}
	// The same name is fine for another user.
	newToken(bob, "laptop", []Scope{ScopeRead}, nil)
	// The schema refuses an unknown scope even if the service let one through.
	if _, err := store.CreatePAT(ctx, NewPAT{UserID: ada.ID, Name: "bad", Hash: HashPAT("bad"), Prefix: "x", Scopes: []Scope{"admin"}}); err == nil {
		t.Fatal("an unknown scope was stored")
	}

	p, u, err := store.FindUsablePAT(ctx, HashPAT(tok))
	if err != nil || p.ID != created.ID || u.ID != ada.ID {
		t.Fatalf("find: %v, %v, %v", p.ID, u.ID, err)
	}
	if _, _, err := store.FindUsablePAT(ctx, HashPAT(tok+"x")); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("unknown token: err = %v", err)
	}

	// last_used_at is written once, then not again within a minute.
	if err := store.TouchPAT(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	var first, second time.Time
	_ = db.QueryRow(ctx, `SELECT last_used_at FROM auth_svc.personal_access_tokens WHERE id = $1`, created.ID).Scan(&first)
	time.Sleep(10 * time.Millisecond)
	_ = store.TouchPAT(ctx, created.ID)
	_ = db.QueryRow(ctx, `SELECT last_used_at FROM auth_svc.personal_access_tokens WHERE id = $1`, created.ID).Scan(&second)
	if first.IsZero() || !first.Equal(second) {
		t.Fatalf("last_used_at %v then %v, want one write", first, second)
	}

	// Expired.
	past := time.Now().Add(-time.Minute)
	expired, _ := newToken(ada, "old", []Scope{ScopeRead}, &past)
	if _, _, err := store.FindUsablePAT(ctx, HashPAT(expired)); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("expired: err = %v", err)
	}

	list, err := store.ListPATs(ctx, ada.ID)
	if err != nil || len(list) != 2 || list[0].Name != "old" || list[1].Name != "laptop" {
		t.Fatalf("list = %+v, %v; want old, laptop", list, err)
	}

	// Disabled: refused. Enabled again: tokens from before stay refused, new
	// ones work.
	if _, err := store.Disable(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.FindUsablePAT(ctx, HashPAT(tok)); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("disabled: err = %v", err)
	}
	if err := store.Enable(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.FindUsablePAT(ctx, HashPAT(tok)); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("enabled again, old token: err = %v", err)
	}
	fresh, _ := newToken(ada, "after", []Scope{ScopeRead}, nil)
	if _, _, err := store.FindUsablePAT(ctx, HashPAT(fresh)); err != nil {
		t.Fatalf("enabled again, new token: err = %v", err)
	}

	// Revoke: only the owner's, then gone.
	if err := store.DeletePAT(ctx, bob.ID, created.ID); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("bob deletes ada's token: err = %v", err)
	}
	if err := store.DeletePAT(ctx, ada.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePAT(ctx, ada.ID, created.ID); !errors.Is(err, ErrPATNotFound) {
		t.Fatalf("second delete: err = %v", err)
	}
}
