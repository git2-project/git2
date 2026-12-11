package authsvc

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/git2-project/git2/internal/secretbox"
	"github.com/go-ldap/ldap/v3"
)

// LDAPDirectory talks to the directory: it checks settings before they are
// saved (FR-23) and signs users in (UC-06 A2). It holds no connection; each
// call dials, works and closes.
type LDAPDirectory struct {
	// Box seals the bind password (GIT2_SECRET_KEY). Without it LDAP is off.
	Box *secretbox.Box
	// TLSConfig is used for ldaps:// and StartTLS; nil means the system
	// roots. ServerName is set from the URL when empty.
	TLSConfig *tls.Config
	// Timeout bounds each call; 0 means 10 seconds.
	Timeout time.Duration
	// MaxGroups bounds the groups read for one user; 0 means maxLDAPGroups.
	MaxGroups int
	// AllowPlaintext lets ldap:// without StartTLS reach any host, not only
	// a loopback address. cmd/git2 sets it outside prod (ENVIRONMENT), for
	// a dev directory in another container; see CheckTransport.
	AllowPlaintext bool
}

// errLDAPPlaintext is the answer to ldap:// without TLS where it is not
// allowed.
const errLDAPPlaintext = "use ldaps:// or start_tls: without TLS the bind password and every user's password travel in clear (plain ldap:// is allowed only on localhost, or outside prod)"

// CheckTransport refuses ldap:// without StartTLS to a host that is not a
// loopback address, unless AllowPlaintext: every sign-in sends the user's
// password to the directory (#65 review). admin-api runs it before saving,
// and every connection runs it again, so settings saved in dev do not send
// passwords in clear once the instance runs in prod.
func (d LDAPDirectory) CheckTransport(s LDAPSettings) error {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "ldap" || s.StartTLS || d.AllowPlaintext || loopbackHost(u.Hostname()) {
		return nil
	}
	return &InputError{msg: errLDAPPlaintext}
}

var (
	// ErrLDAPOff means GIT2_SECRET_KEY is not set.
	ErrLDAPOff = errors.New("LDAP needs GIT2_SECRET_KEY")
	// ErrLDAPBadCredentials: no such user, more than one, or a wrong
	// password. The answer does not say which.
	ErrLDAPBadCredentials = errors.New("invalid credentials")
	// ErrLDAPUnavailable: the directory could not be reached, or refused the
	// service account (UC-06 E2).
	ErrLDAPUnavailable = errors.New("sign-in provider unavailable")
)

// LDAPEntryError means the user's entry cannot be used for sign-in, such as
// one without an email address. The message is written for the user.
type LDAPEntryError struct{ msg string }

func (e *LDAPEntryError) Error() string { return e.msg }

// DirectoryUser is a user the directory signed in.
type DirectoryUser struct {
	DN       string
	Subject  string // the id attribute, see ldapSubject
	Username string // the username attribute, as the directory spells it
	Email    string // as given; the caller normalizes it
	Groups   []string
	// GroupsComplete is false when the directory had more groups for the
	// user than were read. Groups is then only part of them, and the team
	// sync must not remove anything on its account.
	GroupsComplete bool
}

func (d LDAPDirectory) On() bool { return d.Box != nil }

const ldapPasswordContext = "auth_svc.ldap_settings.bind_password"

// SealBindPassword encrypts the service account's password.
func (d LDAPDirectory) SealBindPassword(password string) ([]byte, error) {
	if !d.On() {
		return nil, ErrLDAPOff
	}
	return d.Box.Seal([]byte(password), ldapPasswordContext)
}

// BindPassword decrypts the stored password.
func (d LDAPDirectory) BindPassword(s LDAPSettings) (string, error) {
	if !d.On() {
		return "", ErrLDAPOff
	}
	plain, err := d.Box.Open(s.SealedBindPassword, ldapPasswordContext)
	if err != nil {
		return "", fmt.Errorf("ldap bind password: %w", err)
	}
	return string(plain), nil
}

func (d LDAPDirectory) timeout(ctx context.Context) time.Duration {
	t := d.Timeout
	if t <= 0 {
		t = 10 * time.Second
	}
	if dl, ok := ctx.Deadline(); ok {
		t = min(t, time.Until(dl))
	}
	return max(t, time.Millisecond)
}

// dial connects and, for ldap:// with StartTLS, upgrades the connection.
// The connection is closed when ctx ends or when closeConn is called.
func (d LDAPDirectory) dial(ctx context.Context, s LDAPSettings) (conn *ldap.Conn, closeConn func(), err error) {
	if err := d.CheckTransport(s); err != nil {
		return nil, nil, err
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return nil, nil, err
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if d.TLSConfig != nil {
		tc = d.TLSConfig.Clone()
	}
	if tc.ServerName == "" {
		tc.ServerName = u.Hostname()
	}
	timeout := d.timeout(ctx)
	conn, err = ldap.DialURL(s.URL, ldap.DialWithDialer(&net.Dialer{Timeout: timeout}), ldap.DialWithTLSConfig(tc))
	if err != nil {
		return nil, nil, err
	}
	conn.SetTimeout(timeout)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	closeConn = func() { stop(); _ = conn.Close() }
	if s.StartTLS {
		if err := conn.StartTLS(tc); err != nil {
			closeConn()
			return nil, nil, fmt.Errorf("StartTLS: %w", err)
		}
	}
	return conn, closeConn, nil
}

// Check binds with the service account and searches both bases, as the
// admin saves the settings (FR-23, UC-05 E2). Any failure is an
// *InputError with the directory's reason, for the admin.
func (d LDAPDirectory) Check(ctx context.Context, s LDAPSettings, bindPassword string) error {
	fail := func(step string, err error) error {
		return &InputError{msg: "LDAP check failed: " + step + ": " + err.Error()}
	}
	conn, closeConn, err := d.dial(ctx, s)
	if err != nil {
		return fail("connect", err)
	}
	defer closeConn()
	if err := conn.Bind(s.BindDN, bindPassword); err != nil {
		return fail("bind as "+s.BindDN, err)
	}
	// A size limit of 1: the check needs one answer, not the directory.
	sample := func(base, filter string) error {
		_, err := conn.Search(ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
			1, d.timeLimit(ctx), false, filter, []string{"1.1"}, nil))
		if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
			return nil
		}
		return err
	}
	if err := sample(s.UserBaseDN, s.UserFilter); err != nil {
		return fail("search "+s.UserBaseDN, err)
	}
	if s.GroupBaseDN != "" {
		if err := sample(s.GroupBaseDN, s.GroupFilter); err != nil {
			return fail("search "+s.GroupBaseDN, err)
		}
	}
	return nil
}

// maxLDAPGroups bounds the groups read for one user.
const maxLDAPGroups = 1000

// Authenticate finds the user by username with the service account, binds
// as them with password, and reads their groups with the service account.
// ErrLDAPBadCredentials, ErrLDAPUnavailable (wrapping the cause),
// *LDAPEntryError.
func (d LDAPDirectory) Authenticate(ctx context.Context, s LDAPSettings, username, password string) (DirectoryUser, error) {
	// An empty password is an unauthenticated bind, which directories
	// accept (RFC 4513 5.1.2): it must never get near one.
	if username == "" || password == "" {
		return DirectoryUser{}, ErrLDAPBadCredentials
	}
	unavailable := func(step string, err error) error {
		return fmt.Errorf("%w: %s: %w", ErrLDAPUnavailable, step, err)
	}
	bindPassword, err := d.BindPassword(s)
	if err != nil {
		return DirectoryUser{}, unavailable("bind password", err)
	}
	conn, closeConn, err := d.dial(ctx, s)
	if err != nil {
		return DirectoryUser{}, unavailable("connect", err)
	}
	defer closeConn()
	if err := conn.Bind(s.BindDN, bindPassword); err != nil {
		return DirectoryUser{}, unavailable("service bind", err)
	}

	// The username is escaped, so "*" or ")(" in it are plain characters.
	filter := fmt.Sprintf("(&%s(%s=%s))", s.UserFilter, s.UsernameAttribute, ldap.EscapeFilter(username))
	attrs := []string{s.UsernameAttribute, s.EmailAttribute, s.IDAttribute}
	res, err := conn.Search(ldap.NewSearchRequest(s.UserBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, d.timeLimit(ctx), false, filter, attrs, nil))
	switch {
	case ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) || (err == nil && len(res.Entries) > 1):
		slog.Warn("ldap: more than one entry has this username; the user filter should make it unique",
			"attribute", s.UsernameAttribute)
		return DirectoryUser{}, ErrLDAPBadCredentials
	case err != nil:
		return DirectoryUser{}, unavailable("user search", err)
	case len(res.Entries) == 0:
		return DirectoryUser{}, ErrLDAPBadCredentials
	}
	entry := res.Entries[0]

	if err := conn.Bind(entry.DN, password); err != nil {
		// Any answer from the directory is "no", whatever its code:
		// directories answer a locked or expired account with 53 or 19,
		// and a different status would tell a caller without the password
		// that the account exists (#65 review). Only a failure to get an
		// answer (go-ldap's own codes, 200 and up) means unavailable.
		var le *ldap.Error
		if errors.As(err, &le) && le.ResultCode < ldap.ErrorNetwork {
			if le.ResultCode != ldap.LDAPResultInvalidCredentials {
				slog.Warn("ldap: user bind refused", "dn", entry.DN, "code", le.ResultCode, "reason", ldap.LDAPResultCodeMap[le.ResultCode])
			}
			return DirectoryUser{}, ErrLDAPBadCredentials
		}
		return DirectoryUser{}, unavailable("user bind", err)
	}

	u := DirectoryUser{
		DN:       entry.DN,
		Subject:  ldapSubject(entry.GetEqualFoldRawAttributeValue(s.IDAttribute)),
		Username: entry.GetEqualFoldAttributeValue(s.UsernameAttribute),
		Email:    entry.GetEqualFoldAttributeValue(s.EmailAttribute),
	}
	if u.Subject == "" {
		slog.Warn("ldap: entry has no id attribute", "dn", entry.DN, "attribute", s.IDAttribute)
		return DirectoryUser{}, &LDAPEntryError{msg: "your directory entry has no " + s.IDAttribute + "; ask an administrator"}
	}

	if s.GroupBaseDN != "" {
		// Users often may not read groups, so the service account does.
		if err := conn.Bind(s.BindDN, bindPassword); err != nil {
			return DirectoryUser{}, unavailable("service bind for groups", err)
		}
		gf := fmt.Sprintf("(&%s(%s=%s))", s.GroupFilter, s.GroupMemberAttribute, ldap.EscapeFilter(entry.DN))
		limit := d.MaxGroups
		if limit <= 0 {
			limit = maxLDAPGroups
		}
		gres, err := conn.Search(ldap.NewSearchRequest(s.GroupBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
			limit, d.timeLimit(ctx), false, gf, []string{"1.1"}, nil))
		u.GroupsComplete = true
		if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
			// go-ldap returns the entries read so far with the error.
			slog.Warn("ldap: user is in more groups than are read; team memberships are only added this time",
				"dn", entry.DN, "limit", limit)
			u.GroupsComplete, err = false, nil
		}
		if err != nil {
			return DirectoryUser{}, unavailable("group search", err)
		}
		for _, g := range gres.Entries {
			if n, err := NormalizeDN(g.DN); err == nil {
				u.Groups = append(u.Groups, n)
			}
		}
	}
	return u, nil
}

// timeLimit is the server-side search time limit, in whole seconds.
func (d LDAPDirectory) timeLimit(ctx context.Context) int {
	return max(1, int(d.timeout(ctx)/time.Second))
}

// ldapSubject turns the id attribute's value into the stored subject:
// printable text as it is (entryUUID), anything else as "hex:" and its
// bytes (Active Directory's binary objectGUID). "" when there is none.
func ldapSubject(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if s := string(raw); utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	return "hex:" + hex.EncodeToString(raw)
}
