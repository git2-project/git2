// Package ldaptest is a small LDAP server for tests. It speaks enough of
// LDAPv3 (RFC 4511) over a real socket for a go-ldap client to bind and
// search: simple bind, search with and/or/not/equality/presence/substring
// filters and the base, one-level and subtree scopes, size limits, unbind,
// and TLS: ldaps:// (NewTLS) and StartTLS (Server.StartTLSConfig).
//
// It behaves like a real directory where it matters to a client's safety:
// a simple bind with a DN and an empty password succeeds as an anonymous
// bind (RFC 4513 5.1.2), and only the service account may search.
package ldaptest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

// Entry is one directory entry. Attribute names are matched without regard
// to case; Password is the entry's userPassword, and is never returned.
type Entry struct {
	DN       string
	Password string
	Attrs    map[string][]string
	// BindResult, when not 0, is the result code of every bind with a
	// password as this entry, such as 53 (unwilling to perform) for an
	// account the directory has locked.
	BindResult int
}

// Server is a running test directory.
type Server struct {
	// URL is ldap://127.0.0.1:<port>.
	URL string
	// ServiceDN is the only identity allowed to search.
	ServiceDN string
	// StartTLSConfig, when set, makes the server accept StartTLS with it.
	// Set it before the first connection.
	StartTLSConfig *tls.Config

	ln      net.Listener
	mu      sync.Mutex
	entries []Entry
	conns   map[net.Conn]struct{}
	filters []string
	binds   []string
}

// New starts a directory with these entries, stopped when the test ends.
func New(t testing.TB, serviceDN string, entries ...Entry) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ldaptest: listen: %v", err)
	}
	return start(t, "ldap://", ln, serviceDN, entries)
}

// NewTLS starts a directory that speaks TLS from the first byte, for
// ldaps:// URLs, with this server configuration (see Certificate).
func NewTLS(t testing.TB, cfg *tls.Config, serviceDN string, entries ...Entry) *Server {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatalf("ldaptest: listen: %v", err)
	}
	return start(t, "ldaps://", ln, serviceDN, entries)
}

func start(t testing.TB, scheme string, ln net.Listener, serviceDN string, entries []Entry) *Server {
	s := &Server{URL: scheme + ln.Addr().String(), ServiceDN: serviceDN, ln: ln,
		entries: slices.Clone(entries), conns: map[net.Conn]struct{}{}}
	go s.serve()
	t.Cleanup(s.Close)
	return s
}

// Certificate makes a self-signed certificate for 127.0.0.1 and the names
// given. It returns the server's TLS configuration and a pool that trusts
// it, for the client.
func Certificate(t testing.TB, names ...string) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ldaptest"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              names,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

// Close stops the server and drops every connection: the directory is down.
func (s *Server) Close() {
	_ = s.ln.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

// Put adds the entry, or replaces the one with the same DN.
func (s *Server) Put(e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(e.DN); i >= 0 {
		s.entries[i] = e
		return
	}
	s.entries = append(s.entries, e)
}

// Filters returns every search filter received, as strings.
func (s *Server) Filters() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.filters)
}

// Binds returns the DN of every bind request received.
func (s *Server) Binds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.binds)
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		go s.handle(c)
	}
}

// LDAP result codes and application tags used here.
const (
	resultSuccess          = 0
	resultSizeLimit        = 4
	resultNoSuchObject     = 32
	resultInvalidCreds     = 49
	resultInsufficientAuth = 50
	resultUnwilling        = 53
	resultProtocolError    = 2

	appBindRequest     = 0
	appBindResponse    = 1
	appUnbindRequest   = 2
	appSearchRequest   = 3
	appSearchEntry     = 4
	appSearchDone      = 5
	appExtendedRequest = 23
	appExtendedResp    = 24

	startTLSOID = "1.3.6.1.4.1.1466.20037"
)

func (s *Server) handle(c net.Conn) {
	defer func() {
		_ = c.Close()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	bound := "" // the DN this connection is bound as; "" is anonymous
	conn := c   // becomes the TLS connection after StartTLS
	for {
		p, err := ber.ReadPacket(conn)
		if err != nil {
			return
		}
		if len(p.Children) < 2 {
			return
		}
		id, _ := p.Children[0].Value.(int64)
		op := p.Children[1]
		var out []*ber.Packet
		switch op.Tag {
		case appBindRequest:
			code := s.bind(op, &bound)
			out = []*ber.Packet{result(appBindResponse, code, "")}
		case appUnbindRequest:
			return
		case appSearchRequest:
			out = s.search(op, bound)
		case appExtendedRequest:
			if s.StartTLSConfig == nil || len(op.Children) == 0 || op.Children[0].Data.String() != startTLSOID {
				out = []*ber.Packet{result(appExtendedResp, resultUnwilling, "not supported by ldaptest")}
				break
			}
			if _, err := conn.Write(envelope(id, result(appExtendedResp, resultSuccess, ""))); err != nil {
				return
			}
			tc := tls.Server(conn, s.StartTLSConfig)
			if err := tc.Handshake(); err != nil {
				return
			}
			conn = tc
			continue
		default:
			out = []*ber.Packet{result(appExtendedResp, resultProtocolError, "unsupported operation")}
		}
		for _, o := range out {
			if _, err := conn.Write(envelope(id, o)); err != nil {
				return
			}
		}
	}
}

func (s *Server) bind(op *ber.Packet, bound *string) int {
	if len(op.Children) < 3 {
		return resultProtocolError
	}
	dn, password := str(op.Children[1]), op.Children[2].Data.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binds = append(s.binds, dn)
	*bound = ""
	if password == "" {
		// An unauthenticated bind: it succeeds, and the connection is
		// anonymous. A client that takes this as a sign-in is wrong.
		return resultSuccess
	}
	i := s.index(dn)
	if i >= 0 && s.entries[i].BindResult != 0 {
		return s.entries[i].BindResult
	}
	if i < 0 || s.entries[i].Password == "" || s.entries[i].Password != password {
		return resultInvalidCreds
	}
	*bound = s.entries[i].DN
	return resultSuccess
}

func (s *Server) search(op *ber.Packet, bound string) []*ber.Packet {
	if len(op.Children) < 8 {
		return []*ber.Packet{result(appSearchDone, resultProtocolError, "")}
	}
	base := normDN(str(op.Children[0]))
	scope, _ := op.Children[1].Value.(int64)
	sizeLimit, _ := op.Children[3].Value.(int64)
	filter := op.Children[6]
	var attrs []string
	for _, a := range op.Children[7].Children {
		attrs = append(attrs, str(a))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if f, err := ldap.DecompileFilter(filter); err == nil {
		s.filters = append(s.filters, f)
	}
	if !strings.EqualFold(bound, s.ServiceDN) || bound == "" {
		return []*ber.Packet{result(appSearchDone, resultInsufficientAuth, "only the service account may search")}
	}
	if !slices.ContainsFunc(s.entries, func(e Entry) bool { return inScope(normDN(e.DN), base, 2) }) {
		return []*ber.Packet{result(appSearchDone, resultNoSuchObject, "no such base")}
	}
	var out []*ber.Packet
	for _, e := range s.entries {
		if !inScope(normDN(e.DN), base, scope) || !match(e, filter) {
			continue
		}
		if sizeLimit > 0 && int64(len(out)) == sizeLimit {
			return append(out, result(appSearchDone, resultSizeLimit, ""))
		}
		out = append(out, entryPacket(e, attrs))
	}
	return append(out, result(appSearchDone, resultSuccess, ""))
}

func (s *Server) index(dn string) int {
	n := normDN(dn)
	return slices.IndexFunc(s.entries, func(e Entry) bool { return normDN(e.DN) == n })
}

func inScope(dn, base string, scope int64) bool {
	switch scope {
	case 0:
		return dn == base
	case 1:
		_, parent, ok := strings.Cut(dn, ",")
		return ok && parent == base
	default:
		return dn == base || strings.HasSuffix(dn, ","+base)
	}
}

// match evaluates the filters a sign-in uses: and, or, not, equality,
// substrings and presence. Others match nothing. A client that forgets to
// escape a value sends a substring filter where it meant equality, and
// matching it here lets a test see the difference.
func match(e Entry, f *ber.Packet) bool {
	switch f.Tag {
	case 0:
		for _, c := range f.Children {
			if !match(e, c) {
				return false
			}
		}
		return true
	case 1:
		return slices.ContainsFunc(f.Children, func(c *ber.Packet) bool { return match(e, c) })
	case 2:
		return len(f.Children) == 1 && !match(e, f.Children[0])
	case 3:
		if len(f.Children) != 2 {
			return false
		}
		attr, want := str(f.Children[0]), str(f.Children[1])
		for _, v := range values(e, attr) {
			if strings.EqualFold(v, want) || (isDN(v) && normDN(v) == normDN(want)) {
				return true
			}
		}
		return false
	case 4:
		if len(f.Children) != 2 {
			return false
		}
		return slices.ContainsFunc(values(e, str(f.Children[0])), func(v string) bool {
			return substringsMatch(strings.ToLower(v), f.Children[1].Children)
		})
	case 7:
		return len(values(e, f.Data.String())) > 0
	}
	return false
}

// substringsMatch checks v against initial (tag 0), any (1) and final (2)
// parts, in order, without regard to case.
func substringsMatch(v string, parts []*ber.Packet) bool {
	for i, part := range parts {
		sub := strings.ToLower(part.Data.String())
		switch part.Tag {
		case 0:
			if !strings.HasPrefix(v, sub) {
				return false
			}
			v = v[len(sub):]
		case 2:
			return i == len(parts)-1 && strings.HasSuffix(v, sub)
		default:
			j := strings.Index(v, sub)
			if j < 0 {
				return false
			}
			v = v[j+len(sub):]
		}
	}
	return true
}

func values(e Entry, attr string) []string {
	for k, v := range e.Attrs {
		if strings.EqualFold(k, attr) {
			return v
		}
	}
	return nil
}

func entryPacket(e Entry, attrs []string) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, appSearchEntry, nil, "")
	p.AppendChild(octets(e.DN))
	list := ber.NewSequence("")
	add := func(name string, vals []string) {
		a := ber.NewSequence("")
		a.AppendChild(octets(name))
		set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
		for _, v := range vals {
			set.AppendChild(octets(v))
		}
		a.AppendChild(set)
		list.AppendChild(a)
	}
	switch {
	case slices.Contains(attrs, "1.1"):
	case len(attrs) == 0 || slices.Contains(attrs, "*"):
		for k, v := range e.Attrs {
			add(k, v)
		}
	default:
		// Answered under the name asked for, as servers answer with the
		// schema's name and clients look it up without regard to case.
		for _, a := range attrs {
			if v := values(e, a); len(v) > 0 {
				add(a, v)
			}
		}
	}
	p.AppendChild(list)
	return p
}

func result(app ber.Tag, code int, diag string) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, app, nil, "")
	p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, code, ""))
	p.AppendChild(octets(""))
	p.AppendChild(octets(diag))
	return p
}

func envelope(id int64, op *ber.Packet) []byte {
	p := ber.NewSequence("")
	p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
	p.AppendChild(op)
	return p.Bytes()
}

func octets(s string) *ber.Packet {
	return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
}

func str(p *ber.Packet) string {
	if v, ok := p.Value.(string); ok {
		return v
	}
	return p.Data.String()
}

func isDN(s string) bool { return strings.Contains(s, "=") }

// normDN lowercases a DN and drops the spaces around its separators. A
// string that is not a DN is returned lowercased.
func normDN(s string) string {
	d, err := ldap.ParseDN(s)
	if err != nil {
		return strings.ToLower(s)
	}
	return strings.ToLower(d.String())
}
