package authsvc

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// memSSHKeys is an in-memory SSHKeyStore with the schema's rule: a
// fingerprint is unique across the instance.
type memSSHKeys struct {
	mu   sync.Mutex
	keys map[uuid.UUID]SSHKey
	fail error
}

func newMemSSHKeys() *memSSHKeys { return &memSSHKeys{keys: map[uuid.UUID]SSHKey{}} }

func (m *memSSHKeys) CreateSSHKey(_ context.Context, k SSHKey) (SSHKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return SSHKey{}, m.fail
	}
	for _, o := range m.keys {
		if o.Fingerprint == k.Fingerprint {
			return SSHKey{}, ErrSSHKeyTaken
		}
	}
	k.ID, _ = uuid.NewV7()
	k.CreatedAt = time.Now()
	m.keys[k.ID] = k
	return k, nil
}

func (m *memSSHKeys) ListSSHKeys(_ context.Context, userID uuid.UUID) ([]SSHKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	out := []SSHKey{}
	for _, k := range m.keys {
		if k.UserID == userID {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b SSHKey) int { return strings.Compare(b.ID.String(), a.ID.String()) })
	return out, nil
}

func (m *memSSHKeys) DeleteSSHKey(_ context.Context, userID, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	if k, ok := m.keys[id]; !ok || k.UserID != userID {
		return ErrSSHKeyNotFound
	}
	delete(m.keys, id)
	return nil
}

// authorizedKey returns pub in authorized_keys form with a comment.
func authorizedKey(t *testing.T, pub any, comment string) string {
	t.Helper()
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	if comment != "" {
		line += " " + comment
	}
	return line
}

func ed25519Key(t *testing.T, comment string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return authorizedKey(t, pub, comment)
}

func rsaKey(t *testing.T, bits int) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return authorizedKey(t, &k.PublicKey, "")
}

func TestParseSSHKey(t *testing.T) {
	ed := ed25519Key(t, "deniz@laptop")
	p, err := parseSSHKey("  " + ed + "  ")
	if err != nil {
		t.Fatal(err)
	}
	if p.keyType != ssh.KeyAlgoED25519 || p.comment != "deniz@laptop" || strings.Contains(p.publicKey, "deniz") ||
		!strings.HasPrefix(p.fingerprint, "SHA256:") || len(p.fingerprint) != len("SHA256:")+43 {
		t.Fatalf("parsed = %+v", p)
	}

	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := parseSSHKey(authorizedKey(t, &ec.PublicKey, "")); err != nil || p.keyType != ssh.KeyAlgoECDSA256 {
		t.Fatalf("ecdsa: %+v, %v", p, err)
	}
	if _, err := parseSSHKey(rsaKey(t, 2048)); err != nil {
		t.Fatalf("rsa 2048: %v", err)
	}

	// An SSH certificate is not a plain key.
	_, caPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := ssh.NewSignerFromKey(caPriv)
	if err != nil {
		t.Fatal(err)
	}
	userPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshUser, err := ssh.NewPublicKey(userPub)
	if err != nil {
		t.Fatal(err)
	}
	cert := &ssh.Certificate{Key: sshUser, CertType: ssh.UserCert, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	certLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(cert)))

	_, body, _ := strings.Cut(ed, " ")
	for name, c := range map[string]struct{ in, want string }{
		"empty":       {"", "required"},
		"private key": {"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----", "private key"},
		"two keys":    {ed + "\n" + ed25519Key(t, ""), "one key"},
		"options":     {`command="echo hi" ` + ed, "options"},
		"garbage":     {"ssh-ed25519 not-base64!!", "not a valid"},
		"no type":     {body, "not a valid"},
		"short RSA":   {rsaKey(t, 1024), "2048"},
		"certificate": {certLine, "SSH certificates are not accepted: paste the plain public key"},
		"too long":    {"ssh-ed25519 " + strings.Repeat("A", maxSSHKeyInput), "too long"},
	} {
		if _, err := parseSSHKey(c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one saying %q", name, err, c.want)
		}
	}
}

func TestSSHKeyTitle(t *testing.T) {
	k := parsedSSHKey{keyType: "ssh-ed25519", comment: "deniz@laptop"}
	for _, c := range []struct {
		given string
		key   parsedSSHKey
		want  string
		err   bool
	}{
		{"  work  ", k, "work", false},
		{"", k, "deniz@laptop", false},
		{"", parsedSSHKey{keyType: "ssh-ed25519"}, "ssh-ed25519 key", false},
		{"", parsedSSHKey{keyType: "ssh-rsa", comment: strings.Repeat("c", 150)}, strings.Repeat("c", 100), false},
		{strings.Repeat("t", 101), k, "", true},
		{"a\tb", k, "", true},
		// A comment with a control character is not the user's title: the
		// type stands in, no error.
		{"", parsedSSHKey{keyType: "ssh-ed25519", comment: "deniz\tlaptop"}, "ssh-ed25519 key", false},
	} {
		got, err := sshKeyTitle(c.given, c.key)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("sshKeyTitle(%q, %q) = %q, %v; want %q, error %v", c.given, c.key.comment, got, err, c.want, c.err)
		}
	}
}

// sshHarness is the handler with SSH keys and two signed-in users.
type sshHarness struct {
	*harness
	keys     *memSSHKeys
	ada, bob string
}

func newSSHHarness(t *testing.T) *sshHarness {
	t.Helper()
	keys := newMemSSHKeys()
	h := newHarnessWith(t, func(d *Deps, store *memStore) {
		d.SSHKeys = keys
		d.PATs = newMemPATs(store)
	})
	h.register("ada@example.com", "ada")
	h.register("bob@example.com", "bob")
	ada, _ := h.login("ada@example.com")
	bob, _ := h.login("bob@example.com")
	return &sshHarness{harness: h, keys: keys, ada: ada, bob: bob}
}

// FR-19: add, list with fingerprints, delete; malformed and duplicate keys
// are refused.
func TestSSHKeys(t *testing.T) {
	h := newSSHHarness(t)
	key := ed25519Key(t, "ada@laptop")

	rec := h.do(http.MethodPost, "/api/auth/ssh-keys", h.ada, AddSSHKeyRequest{Key: key})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: status %d body %s", rec.Code, rec.Body)
	}
	var added SSHKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(key))
	if added.Title != "ada@laptop" || added.Fingerprint != ssh.FingerprintSHA256(pub) || added.KeyType != "ssh-ed25519" || strings.Contains(added.PublicKey, "laptop") {
		t.Fatalf("added = %+v", added)
	}

	// The same key again: on this account or on another, 409 either way.
	for name, session := range map[string]string{"same user": h.ada, "other user": h.bob} {
		if rec := h.do(http.MethodPost, "/api/auth/ssh-keys", session, AddSSHKeyRequest{Title: "again", Key: key}); rec.Code != http.StatusConflict {
			t.Errorf("%s adds a taken key: status %d, want 409", name, rec.Code)
		}
	}
	if rec := h.do(http.MethodPost, "/api/auth/ssh-keys", h.ada, AddSSHKeyRequest{Key: "ssh-ed25519 nope"}); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed key: status %d, want 400", rec.Code)
	}
	if rec := h.do(http.MethodPost, "/api/auth/ssh-keys", h.ada, `{"key":"x","user_id":"y"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: status %d, want 400", rec.Code)
	}

	var list SSHKeyListResponse
	rec = h.do(http.MethodGet, "/api/auth/ssh-keys", h.ada, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Keys) != 1 || list.Keys[0].ID != added.ID {
		t.Fatalf("ada's list: %s", rec.Body)
	}
	rec = h.do(http.MethodGet, "/api/auth/ssh-keys", h.bob, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Keys) != 0 {
		t.Fatalf("bob's list: %s", rec.Body)
	}

	if rec := h.do(http.MethodDelete, "/api/auth/ssh-keys/"+added.ID.String(), h.bob, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob deletes ada's key: status %d, want 404", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/auth/ssh-keys/"+added.ID.String(), h.ada, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: status %d", rec.Code)
	}
	if rec := h.do(http.MethodDelete, "/api/auth/ssh-keys/"+added.ID.String(), h.ada, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete: status %d, want 404", rec.Code)
	}
	// Once deleted, the key can be added again.
	if rec := h.do(http.MethodPost, "/api/auth/ssh-keys", h.bob, AddSSHKeyRequest{Key: key}); rec.Code != http.StatusCreated {
		t.Fatalf("re-add after delete: status %d", rec.Code)
	}
}

// Keys are managed with a session only, like tokens: a PAT gets 403 and no
// credentials get 401.
func TestSSHKeyRoutesNeedASession(t *testing.T) {
	h := newSSHHarness(t)
	token := "git2_pat_" + strings.Repeat("a", 40)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/auth/ssh-keys"},
		{http.MethodPost, "/api/auth/ssh-keys"},
		{http.MethodDelete, "/api/auth/ssh-keys/" + uuid.NewString()},
	} {
		if rec := h.do(c.method, c.path, token, AddSSHKeyRequest{Key: ed25519Key(t, "")}); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a PAT: status %d, want 403", c.method, c.path, rec.Code)
		}
		if rec := h.do(c.method, c.path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without credentials: status %d, want 401", c.method, c.path, rec.Code)
		}
	}
	if len(h.keys.keys) != 0 {
		t.Fatal("a key was added without a session")
	}
}

// A database fault is a 503, never a 401.
func TestSSHKeyStoreFault(t *testing.T) {
	h := newSSHHarness(t)
	h.keys.fail = errors.New("connection refused")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/auth/ssh-keys", nil},
		{http.MethodPost, "/api/auth/ssh-keys", AddSSHKeyRequest{Key: ed25519Key(t, "")}},
		{http.MethodDelete, "/api/auth/ssh-keys/" + uuid.NewString(), nil},
	} {
		if rec := h.do(c.method, c.path, h.ada, c.body); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s: status %d, want 503", c.method, c.path, rec.Code)
		}
	}
}
