package authsvc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// LDAP sign-in settings, LDAP identities and group-to-team mappings
// (011_auth_ldap.sql, docs/design/ldap-v0.md). admin-api saves the settings
// and mappings through this file; ldap_signin.go uses them.

var (
	// ErrLDAPNotConfigured means there are no LDAP settings.
	ErrLDAPNotConfigured = errors.New("LDAP is not configured")
	ErrMappingNotFound   = errors.New("group mapping not found")
	ErrMappingExists     = errors.New("this group is already mapped to this team")
	// ErrLDAPIDAttributeLocked: every link is keyed by the old id
	// attribute's values, so with another one each linked user would be
	// refused as "belongs to another git2 account" (#65 review).
	ErrLDAPIDAttributeLocked = errors.New("id_attribute cannot change while accounts are linked to directory entries; delete the LDAP settings first")
)

// Defaults for the fields an admin may leave empty. They fit OpenLDAP; an
// Active Directory needs sAMAccountName and objectGUID, see the design note.
const (
	DefaultLDAPUserFilter   = "(objectClass=person)"
	DefaultLDAPUsernameAttr = "uid"
	DefaultLDAPEmailAttr    = "mail"
	DefaultLDAPIDAttr       = "entryUUID"
	// groupOfUniqueNames is left out: its members are in uniqueMember, so
	// it needs group_member_attribute uniqueMember too (#65 review).
	DefaultLDAPGroupFilter     = "(|(objectClass=groupOfNames)(objectClass=group))"
	DefaultLDAPGroupMemberAttr = "member"
)

// LDAPSettings is the one directory of the instance.
type LDAPSettings struct {
	URL      string // ldap:// or ldaps://
	StartTLS bool   // ldap:// only
	BindDN   string
	// SealedBindPassword is the service account's password, sealed with
	// LDAPDirectory.SealBindPassword.
	SealedBindPassword   []byte
	UserBaseDN           string
	UserFilter           string
	UsernameAttribute    string
	EmailAttribute       string
	IDAttribute          string
	GroupBaseDN          string // "": groups are not read, and no team is synced
	GroupFilter          string
	GroupMemberAttribute string
	Enabled              bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ApplyDefaults trims every field and fills the empty optional ones.
func (s *LDAPSettings) ApplyDefaults() {
	for _, f := range []*string{&s.URL, &s.BindDN, &s.UserBaseDN, &s.UserFilter, &s.UsernameAttribute,
		&s.EmailAttribute, &s.IDAttribute, &s.GroupBaseDN, &s.GroupFilter, &s.GroupMemberAttribute} {
		*f = strings.TrimSpace(*f)
	}
	for f, def := range map[*string]string{
		&s.UserFilter: DefaultLDAPUserFilter, &s.UsernameAttribute: DefaultLDAPUsernameAttr,
		&s.EmailAttribute: DefaultLDAPEmailAttr, &s.IDAttribute: DefaultLDAPIDAttr,
		&s.GroupFilter: DefaultLDAPGroupFilter, &s.GroupMemberAttribute: DefaultLDAPGroupMemberAttr,
	} {
		if *f == "" {
			*f = def
		}
	}
}

// An attribute description: a name or a numeric OID.
var ldapAttrPattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]{0,63}|[0-9]+(\.[0-9]+)+)$`)

// CheckLDAPSettings validates what an admin sends, after ApplyDefaults. It
// does not reach the directory; LDAPDirectory.Check does.
func CheckLDAPSettings(s LDAPSettings) error {
	var errs []string
	u, err := url.Parse(s.URL)
	switch {
	case err != nil || (u.Scheme != "ldap" && u.Scheme != "ldaps") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || len(s.URL) > 2048:
		errs = append(errs, "url must be ldap://host[:port] or ldaps://host[:port]")
	case s.StartTLS && u.Scheme == "ldaps":
		errs = append(errs, "start_tls is for ldap:// URLs; ldaps:// is TLS already")
	case u.Scheme == "ldap" && !s.StartTLS && !loopbackHost(u.Hostname()):
		// Every user's password goes to the directory on each sign-in.
		errs = append(errs, "use ldaps:// or start_tls: without TLS the bind password and every user's password travel in clear (plain ldap:// is allowed only on localhost)")
	}
	dn := func(field, v string, required bool) {
		switch {
		case v == "" && required:
			errs = append(errs, field+" is required")
		case len(v) > 1024:
			errs = append(errs, field+" must be at most 1024 characters")
		case v != "":
			if _, err := ldap.ParseDN(v); err != nil {
				errs = append(errs, field+" is not a valid DN")
			}
		}
	}
	dn("bind_dn", s.BindDN, true)
	dn("user_base_dn", s.UserBaseDN, true)
	dn("group_base_dn", s.GroupBaseDN, false)
	for field, v := range map[string]string{"user_filter": s.UserFilter, "group_filter": s.GroupFilter} {
		if _, err := ldap.CompileFilter(v); err != nil || len(v) > 1024 || !strings.HasPrefix(v, "(") {
			errs = append(errs, field+" must be an LDAP filter in parentheses, such as (objectClass=person)")
		}
	}
	for field, v := range map[string]string{
		"username_attribute": s.UsernameAttribute, "email_attribute": s.EmailAttribute,
		"id_attribute": s.IDAttribute, "group_member_attribute": s.GroupMemberAttribute,
	} {
		if !ldapAttrPattern.MatchString(v) {
			errs = append(errs, field+" must be an attribute name, such as uid")
		}
	}
	if len(errs) == 0 {
		return nil
	}
	// Map iteration order varies; the message should not.
	slices.Sort(errs)
	return &InputError{msg: strings.Join(errs, "; ")}
}

// loopbackHost is true for localhost and loopback addresses, where plain
// ldap:// does not leave the machine (a local directory or a TLS proxy).
func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// CheckBindPassword allows 1-1024 bytes.
func CheckBindPassword(s string) error {
	if s == "" || len(s) > 1024 {
		return &InputError{msg: "bind_password must be 1-1024 characters"}
	}
	return nil
}

// NormalizeDN parses a DN and returns the form mappings are stored and
// compared in: attribute types and values lowercased, RDNs joined by ",".
func NormalizeDN(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 1024 {
		return "", &InputError{msg: "group_dn must be a DN of 1-1024 characters"}
	}
	d, err := ldap.ParseDN(s)
	if err != nil || len(d.RDNs) == 0 {
		return "", &InputError{msg: "group_dn is not a valid DN"}
	}
	return strings.ToLower(d.String()), nil
}

const ldapSettingsColumns = `url, start_tls, bind_dn, bind_password_sealed, user_base_dn, user_filter,
	username_attribute, email_attribute, id_attribute, group_base_dn, group_filter,
	group_member_attribute, enabled, created_at, updated_at`

func scanLDAPSettings(row pgx.Row) (LDAPSettings, error) {
	var s LDAPSettings
	err := row.Scan(&s.URL, &s.StartTLS, &s.BindDN, &s.SealedBindPassword, &s.UserBaseDN, &s.UserFilter,
		&s.UsernameAttribute, &s.EmailAttribute, &s.IDAttribute, &s.GroupBaseDN, &s.GroupFilter,
		&s.GroupMemberAttribute, &s.Enabled, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return LDAPSettings{}, ErrLDAPNotConfigured
	}
	if err != nil {
		return LDAPSettings{}, fmt.Errorf("ldap settings: %w", err)
	}
	return s, nil
}

// GetLDAPSettings returns the settings. ErrLDAPNotConfigured.
func (s *PostgresStore) GetLDAPSettings(ctx context.Context) (LDAPSettings, error) {
	return scanLDAPSettings(s.db.QueryRow(ctx, `SELECT `+ldapSettingsColumns+` FROM auth_svc.ldap_settings`))
}

// PutLDAPSettings creates or replaces the settings. A nil
// SealedBindPassword keeps the stored password; with no row yet it is an
// error, so callers check first.
// ErrLDAPIDAttributeLocked when id_attribute changes while identities are
// linked; the check is part of the same statement.
func (s *PostgresStore) PutLDAPSettings(ctx context.Context, in LDAPSettings) (LDAPSettings, error) {
	out, err := scanLDAPSettings(s.db.QueryRow(ctx, `
		INSERT INTO auth_svc.ldap_settings (id, url, start_tls, bind_dn, bind_password_sealed, user_base_dn,
			user_filter, username_attribute, email_attribute, id_attribute, group_base_dn, group_filter,
			group_member_attribute, enabled)
		VALUES (TRUE, $1, $2, $3, COALESCE($4, ''::bytea), $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (id) DO UPDATE SET
			url = EXCLUDED.url, start_tls = EXCLUDED.start_tls, bind_dn = EXCLUDED.bind_dn,
			bind_password_sealed = COALESCE($4, ldap_settings.bind_password_sealed),
			user_base_dn = EXCLUDED.user_base_dn, user_filter = EXCLUDED.user_filter,
			username_attribute = EXCLUDED.username_attribute, email_attribute = EXCLUDED.email_attribute,
			id_attribute = EXCLUDED.id_attribute, group_base_dn = EXCLUDED.group_base_dn,
			group_filter = EXCLUDED.group_filter, group_member_attribute = EXCLUDED.group_member_attribute,
			enabled = EXCLUDED.enabled, updated_at = now()
		WHERE ldap_settings.id_attribute = EXCLUDED.id_attribute
			OR NOT EXISTS (SELECT 1 FROM auth_svc.ldap_identities)
		RETURNING `+ldapSettingsColumns,
		in.URL, in.StartTLS, in.BindDN, in.SealedBindPassword, in.UserBaseDN, in.UserFilter,
		in.UsernameAttribute, in.EmailAttribute, in.IDAttribute, in.GroupBaseDN, in.GroupFilter,
		in.GroupMemberAttribute, in.Enabled))
	if errors.Is(err, ErrLDAPNotConfigured) {
		// An upsert always returns its row, unless the WHERE of the update
		// held it back: the row exists, links exist, and id_attribute
		// changed.
		return LDAPSettings{}, ErrLDAPIDAttributeLocked
	}
	return out, err
}

// DeleteLDAPSettings removes the settings and every LDAP identity link
// (ON DELETE CASCADE); the users and the group mappings stay.
// ErrLDAPNotConfigured.
func (s *PostgresStore) DeleteLDAPSettings(ctx context.Context) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM auth_svc.ldap_settings`)
	if err != nil {
		return fmt.Errorf("delete ldap settings: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLDAPNotConfigured
	}
	return nil
}

// LDAPGroupMapping puts the members of an LDAP group in a team.
type LDAPGroupMapping struct {
	ID        uuid.UUID
	GroupDN   string // normalized, see NormalizeDN
	TeamID    uuid.UUID
	TeamName  string
	Role      Role // a team role
	CreatedAt time.Time
}

// ListLDAPGroupMappings returns every mapping, by group, then team name.
func (s *PostgresStore) ListLDAPGroupMappings(ctx context.Context) ([]LDAPGroupMapping, error) {
	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.group_dn, m.team_id, t.name, m.role, m.created_at
		FROM auth_svc.ldap_group_mappings m JOIN auth_svc.teams t ON t.id = m.team_id
		ORDER BY m.group_dn, t.name`)
	if err != nil {
		return nil, fmt.Errorf("list ldap group mappings: %w", err)
	}
	ms, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (LDAPGroupMapping, error) {
		var m LDAPGroupMapping
		err := row.Scan(&m.ID, &m.GroupDN, &m.TeamID, &m.TeamName, &m.Role, &m.CreatedAt)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("list ldap group mappings: %w", err)
	}
	return ms, nil
}

// CreateLDAPGroupMapping stores m (GroupDN normalized, Role a team role).
// ErrTeamNotFound, ErrMappingExists.
func (s *PostgresStore) CreateLDAPGroupMapping(ctx context.Context, m LDAPGroupMapping) (LDAPGroupMapping, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return LDAPGroupMapping{}, fmt.Errorf("generate mapping id: %w", err)
	}
	err = s.db.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO auth_svc.ldap_group_mappings (id, group_dn, team_id, role) VALUES ($1, $2, $3, $4)
			RETURNING id, group_dn, team_id, role, created_at
		)
		SELECT ins.id, ins.group_dn, ins.team_id, t.name, ins.role, ins.created_at
		FROM ins JOIN auth_svc.teams t ON t.id = ins.team_id`, id, m.GroupDN, m.TeamID, m.Role).
		Scan(&m.ID, &m.GroupDN, &m.TeamID, &m.TeamName, &m.Role, &m.CreatedAt)
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "ldap_group_mappings_team_fkey":
		return LDAPGroupMapping{}, ErrTeamNotFound
	case isUniqueViolation(err, "ldap_group_mappings_group_team_key"):
		return LDAPGroupMapping{}, ErrMappingExists
	case err != nil:
		return LDAPGroupMapping{}, fmt.Errorf("insert ldap group mapping: %w", err)
	}
	return m, nil
}

// DeleteLDAPGroupMapping removes the mapping. The memberships it made stay
// until each member's next LDAP sign-in. ErrMappingNotFound.
func (s *PostgresStore) DeleteLDAPGroupMapping(ctx context.Context, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM auth_svc.ldap_group_mappings WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete ldap group mapping: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrMappingNotFound
	}
	return nil
}

// FindUserByLDAPSubject returns the user linked to the directory entry.
// ErrNotFound.
func (s *PostgresStore) FindUserByLDAPSubject(ctx context.Context, subject string) (User, error) {
	return s.findOne(ctx, `
		SELECT `+prefixed("u.", userColumns)+`
		FROM auth_svc.ldap_identities i JOIN auth_svc.users u ON u.id = i.user_id
		WHERE i.subject = $1`, subject)
}

// LinkLDAPIdentity links the directory entry to an existing user.
// ErrIdentityTaken when the user already has another entry or the entry is
// already linked; ErrLDAPNotConfigured when the settings were just removed.
func (s *PostgresStore) LinkLDAPIdentity(ctx context.Context, subject string, userID uuid.UUID, dn string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO auth_svc.ldap_identities (subject, user_id, dn) VALUES ($1, $2, $3)`,
		subject, userID, dn)
	return ldapIdentityErr(err)
}

// CreateUserWithLDAPIdentity creates the user and links the entry to it in
// one transaction. ErrEmailExists, ErrUsernameExists, ErrIdentityTaken.
func (s *PostgresStore) CreateUserWithLDAPIdentity(ctx context.Context, u User, subject, dn string) (User, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	created, err := insertUser(ctx, tx, u)
	if err != nil {
		return User{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO auth_svc.ldap_identities (subject, user_id, dn) VALUES ($1, $2, $3)`,
		subject, created.ID, dn)
	if err := ldapIdentityErr(err); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit: %w", err)
	}
	return created, nil
}

func ldapIdentityErr(err error) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case isUniqueViolation(err, "ldap_identities_pkey"), isUniqueViolation(err, "ldap_identities_user_key"):
		return ErrIdentityTaken
	case errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "ldap_identities_settings_fkey":
		return ErrLDAPNotConfigured
	}
	return fmt.Errorf("link ldap identity: %w", err)
}

// TouchLDAPIdentity records a sign-in and where the entry is now.
func (s *PostgresStore) TouchLDAPIdentity(ctx context.Context, subject, dn string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE auth_svc.ldap_identities SET dn = $2, last_sign_in_at = now() WHERE subject = $1`, subject, dn)
	if err != nil {
		return fmt.Errorf("touch ldap identity: %w", err)
	}
	return nil
}

// SyncLDAPTeams makes the user's LDAP-made memberships match the mappings
// of groupDNs (normalized), in one statement (FR-24):
//
//   - a mapped team the user is not in: added, marked from_ldap;
//   - a from_ldap membership: its role follows the mappings (maintainer if
//     any of the user's groups maps to the team as maintainer);
//   - a from_ldap membership no group maps to any more: removed;
//   - a membership an admin made is never changed or removed.
func (s *PostgresStore) SyncLDAPTeams(ctx context.Context, userID uuid.UUID, groupDNs []string, complete bool) error {
	if groupDNs == nil {
		groupDNs = []string{}
	}
	if !complete {
		// Part of the groups only: a team missing from them may still be
		// the user's, and a maintainer mapping may be among the unread
		// groups. So add what is new and change nothing else.
		_, err := s.db.Exec(ctx, `
			INSERT INTO auth_svc.team_members (team_id, user_id, role, from_ldap)
			SELECT team_id, $1,
				CASE WHEN bool_or(role = 'maintainer') THEN 'maintainer' ELSE 'member' END, TRUE
			FROM auth_svc.ldap_group_mappings
			WHERE group_dn = ANY($2::text[])
			GROUP BY team_id
			ON CONFLICT (team_id, user_id) DO NOTHING`, userID, groupDNs)
		if err != nil {
			return fmt.Errorf("sync ldap teams (partial): %w", err)
		}
		return nil
	}
	_, err := s.db.Exec(ctx, `
		WITH wanted AS (
			SELECT team_id,
				CASE WHEN bool_or(role = 'maintainer') THEN 'maintainer' ELSE 'member' END AS role
			FROM auth_svc.ldap_group_mappings
			WHERE group_dn = ANY($2::text[])
			GROUP BY team_id
		), removed AS (
			DELETE FROM auth_svc.team_members m
			WHERE m.user_id = $1 AND m.from_ldap AND m.team_id NOT IN (SELECT team_id FROM wanted)
		)
		INSERT INTO auth_svc.team_members (team_id, user_id, role, from_ldap)
		SELECT team_id, $1, role, TRUE FROM wanted
		ON CONFLICT (team_id, user_id) DO UPDATE SET role = EXCLUDED.role
			WHERE team_members.from_ldap AND team_members.role <> EXCLUDED.role`, userID, groupDNs)
	if err != nil {
		return fmt.Errorf("sync ldap teams: %w", err)
	}
	return nil
}
