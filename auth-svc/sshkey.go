package authsvc

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// SSH public keys of users: docs/design/ssh-keys-v0.md (WBS-3.2, FR-19).

const (
	// maxSSHKeyInput bounds the pasted text. A 16384-bit RSA key is under
	// 3 KiB in authorized_keys form.
	maxSSHKeyInput = 16 << 10
	minRSAKeyBits  = 2048
	maxSSHTitleLen = 100
)

// sshKeyTypes are the key types git2 accepts. DSA (ssh-dss) is refused:
// OpenSSH itself turned it off in 7.0. Certificates are refused too.
var sshKeyTypes = map[string]bool{
	ssh.KeyAlgoED25519:    true,
	ssh.KeyAlgoECDSA256:   true,
	ssh.KeyAlgoECDSA384:   true,
	ssh.KeyAlgoECDSA521:   true,
	ssh.KeyAlgoSKED25519:  true,
	ssh.KeyAlgoSKECDSA256: true,
	ssh.KeyAlgoRSA:        true,
}

var (
	ErrSSHKeyNotFound = errors.New("SSH key not found")
	// ErrSSHKeyTaken means the key is already on an account, this one or
	// another. The answer does not say which.
	ErrSSHKeyTaken = errors.New("this key is already in use; each key can be added once")
)

// SSHKey is a stored public key.
type SSHKey struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	Title       string
	KeyType     string
	PublicKey   string
	Fingerprint string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
}

// SSHKeyStore manages a user's keys. PostgresStore is the real one.
type SSHKeyStore interface {
	// CreateSSHKey stores the key. ErrSSHKeyTaken.
	CreateSSHKey(ctx context.Context, k SSHKey) (SSHKey, error)
	// ListSSHKeys returns the user's keys, newest first.
	ListSSHKeys(ctx context.Context, userID uuid.UUID) ([]SSHKey, error)
	// DeleteSSHKey removes one of the user's keys. ErrSSHKeyNotFound, also
	// for another user's key.
	DeleteSSHKey(ctx context.Context, userID, id uuid.UUID) error
}

// parsedSSHKey is a checked key, ready to store.
type parsedSSHKey struct {
	keyType, publicKey, fingerprint, comment string
}

// parseSSHKey checks one OpenSSH public key line ("<type> <base64> [comment]")
// and returns it without options or comment. The errors are written for
// the user.
func parseSSHKey(in string) (parsedSSHKey, error) {
	in = strings.TrimSpace(in)
	switch {
	case in == "":
		return parsedSSHKey{}, errors.New("key is required")
	case len(in) > maxSSHKeyInput:
		return parsedSSHKey{}, errors.New("key is too long")
	case strings.Contains(in, "PRIVATE KEY"):
		// Said plainly: pasting the wrong file is the most common mistake,
		// and the user should replace that key.
		return parsedSSHKey{}, errors.New("this is a private key: paste the public key (the .pub file) instead, and keep the private key secret")
	case strings.ContainsAny(in, "\r\n"):
		return parsedSSHKey{}, errors.New("paste one key only, on one line")
	}
	pub, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(in))
	if err != nil {
		return parsedSSHKey{}, errors.New("not a valid SSH public key: paste the contents of your .pub file")
	}
	if len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
		return parsedSSHKey{}, errors.New("paste the key alone, without authorized_keys options")
	}
	typ := pub.Type()
	if _, isCert := pub.(*ssh.Certificate); isCert {
		return parsedSSHKey{}, errors.New("SSH certificates are not accepted: paste the plain public key")
	}
	if !sshKeyTypes[typ] {
		return parsedSSHKey{}, fmt.Errorf("key type %s is not accepted: use ed25519, ecdsa or rsa (at least %d bits)", typ, minRSAKeyBits)
	}
	if typ == ssh.KeyAlgoRSA {
		ck, ok := pub.(ssh.CryptoPublicKey)
		if !ok {
			return parsedSSHKey{}, errors.New("not a valid SSH public key")
		}
		rk, ok := ck.CryptoPublicKey().(*rsa.PublicKey)
		if !ok || rk.N.BitLen() < minRSAKeyBits {
			return parsedSSHKey{}, fmt.Errorf("RSA keys must have at least %d bits", minRSAKeyBits)
		}
	}
	return parsedSSHKey{
		keyType:     typ,
		publicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))),
		fingerprint: ssh.FingerprintSHA256(pub),
		comment:     strings.TrimSpace(comment),
	}, nil
}

// sshKeyTitle is the title given, else the key's comment, else its type.
// Only a title the user typed is refused for control characters; a comment
// that has them (a tab, say) is replaced by the type, since the user never
// typed it as a title (#64 review).
func sshKeyTitle(given string, k parsedSSHKey) (string, error) {
	control := func(s string) bool {
		return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
	}
	t := strings.TrimSpace(given)
	if t != "" && control(t) {
		return "", errors.New("title must not contain control characters")
	}
	if t == "" && !control(k.comment) {
		t = k.comment
	}
	if t == "" {
		t = k.keyType + " key"
	}
	if r := []rune(t); len(r) > maxSSHTitleLen {
		if strings.TrimSpace(given) != "" {
			return "", fmt.Errorf("title must be at most %d characters", maxSSHTitleLen)
		}
		t = string(r[:maxSSHTitleLen]) // a long comment is cut, not refused
	}
	return t, nil
}
