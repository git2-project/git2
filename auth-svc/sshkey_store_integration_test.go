package authsvc

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/git2-project/git2/internal/database"
	"github.com/google/uuid"
)

// TestPostgresSSHKeys runs against a real database with the migrations
// applied. It is skipped unless TEST_POSTGRES_DSN is set.
func TestPostgresSSHKeys(t *testing.T) {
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

	newUser := func() User {
		t.Helper()
		suffix := uuid.NewString()[:8]
		u, err := store.Create(ctx, User{Email: "ssh-" + suffix + "@example.com", Username: "ssh-" + suffix, PasswordHash: "x", IsActive: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM auth_svc.users WHERE id = $1`, u.ID) })
		return u
	}
	ada, bob := newUser(), newUser()

	parsed, err := parseSSHKey(ed25519Key(t, "ada@laptop"))
	if err != nil {
		t.Fatal(err)
	}
	key := SSHKey{UserID: ada.ID, Title: "laptop", KeyType: parsed.keyType, PublicKey: parsed.publicKey, Fingerprint: parsed.fingerprint}
	created, err := store.CreateSSHKey(ctx, key)
	if err != nil || created.Fingerprint != parsed.fingerprint || created.LastUsedAt != nil {
		t.Fatalf("create: %+v, %v", created, err)
	}

	// The fingerprint is unique across the instance.
	other := key
	other.UserID = bob.ID
	if _, err := store.CreateSSHKey(ctx, other); !errors.Is(err, ErrSSHKeyTaken) {
		t.Fatalf("same key for bob: err = %v, want ErrSSHKeyTaken", err)
	}
	// The schema refuses a fingerprint that is not SHA256:<43 base64>.
	bad := key
	bad.Fingerprint = "MD5:aa:bb"
	if _, err := store.CreateSSHKey(ctx, bad); err == nil {
		t.Fatal("a malformed fingerprint was stored")
	}

	second, _ := parseSSHKey(ed25519Key(t, ""))
	if _, err := store.CreateSSHKey(ctx, SSHKey{UserID: ada.ID, Title: "desktop", KeyType: second.keyType, PublicKey: second.publicKey, Fingerprint: second.fingerprint}); err != nil {
		t.Fatal(err)
	}
	list, err := store.ListSSHKeys(ctx, ada.ID)
	if err != nil || len(list) != 2 || list[0].Title != "desktop" || list[1].Title != "laptop" {
		t.Fatalf("list = %+v, %v; want desktop, laptop", list, err)
	}

	if err := store.DeleteSSHKey(ctx, bob.ID, created.ID); !errors.Is(err, ErrSSHKeyNotFound) {
		t.Fatalf("bob deletes ada's key: err = %v", err)
	}
	if err := store.DeleteSSHKey(ctx, ada.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	// Free again once deleted.
	if _, err := store.CreateSSHKey(ctx, other); err != nil {
		t.Fatalf("bob adds the freed key: %v", err)
	}

	// Deleting a user deletes their keys.
	if _, err := db.Exec(ctx, `DELETE FROM auth_svc.users WHERE id = $1`, ada.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM auth_svc.ssh_keys WHERE user_id = $1`, ada.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("%d keys left after the user was deleted", n)
	}
}
