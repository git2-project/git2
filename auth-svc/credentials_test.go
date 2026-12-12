package authsvc

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestCredentialsCheck(t *testing.T) {
	h := newPATHarness(t)
	write, _ := h.create("git", ScopeWrite)
	read, _ := h.create("ci", ScopeRead)
	h.register("bob@example.com", "bob")
	creds := NewCredentials(h.pats)
	ctx := context.Background()

	u, scopes, err := creds.Check(ctx, "Ada", write)
	if err != nil || u.Username != "ada" || !slices.Equal(scopes, []Scope{ScopeRead, ScopeWrite}) {
		t.Fatalf("write token: %v, %v, %v", u.Username, scopes, err)
	}
	if _, scopes, err = creds.Check(ctx, "ada", read); err != nil || !slices.Equal(scopes, []Scope{ScopeRead}) {
		t.Fatalf("read token: %v, %v", scopes, err)
	}

	for name, c := range map[string]struct{ username, secret string }{
		"the account password": {"ada", "s3cret-pass"},
		"another user's name":  {"bob", write},
		"unknown user":         {"nobody", write},
		"unknown token":        {"ada", "git2_pat_" + "0000000000000000000000000000000000000000"},
		"token with a typo":    {"ada", write[:len(write)-1]},
		"empty":                {"ada", ""},
	} {
		if _, _, err := creds.Check(ctx, c.username, c.secret); !errors.Is(err, ErrBadCredentials) {
			t.Errorf("%s: err = %v, want ErrBadCredentials", name, err)
		}
	}

	ada, _ := h.store.FindByEmail(ctx, "ada@example.com")
	if _, err := h.store.Disable(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := creds.Check(ctx, "ada", write); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("disabled account: err = %v, want ErrBadCredentials", err)
	}
}

// A store fault is not a refusal: the caller must answer 503, not 401.
func TestCredentialsStoreFaultIsNotBadCredentials(t *testing.T) {
	h := newPATHarness(t)
	token, _ := h.create("git", ScopeWrite)
	fault := errors.New("connection refused")
	h.pats.setFail(fault)
	if _, _, err := NewCredentials(h.pats).Check(context.Background(), "ada", token); !errors.Is(err, fault) || errors.Is(err, ErrBadCredentials) {
		t.Fatalf("err = %v, want the store fault", err)
	}
}
