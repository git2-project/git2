package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
)

// LDAP settings and group mappings (FR-23, FR-24, UC-05 steps 3-6,
// docs/design/ldap-v0.md). They live in auth-svc; these routes save them.

// LDAPStore is what the LDAP routes need from auth-svc.
// authsvc.PostgresStore implements it.
type LDAPStore interface {
	GetLDAPSettings(ctx context.Context) (authsvc.LDAPSettings, error)
	PutLDAPSettings(ctx context.Context, s authsvc.LDAPSettings) (authsvc.LDAPSettings, error)
	DeleteLDAPSettings(ctx context.Context) error
	ListLDAPGroupMappings(ctx context.Context) ([]authsvc.LDAPGroupMapping, error)
	CreateLDAPGroupMapping(ctx context.Context, m authsvc.LDAPGroupMapping) (authsvc.LDAPGroupMapping, error)
	DeleteLDAPGroupMapping(ctx context.Context, id uuid.UUID) error
}

// LDAPSettings is the contract's LdapSettings. The bind password is never
// in it, only whether one is set.
type LDAPSettings struct {
	URL                  string    `json:"url"`
	StartTLS             bool      `json:"start_tls"`
	BindDN               string    `json:"bind_dn"`
	HasBindPassword      bool      `json:"has_bind_password"`
	UserBaseDN           string    `json:"user_base_dn"`
	UserFilter           string    `json:"user_filter"`
	UsernameAttribute    string    `json:"username_attribute"`
	EmailAttribute       string    `json:"email_attribute"`
	IDAttribute          string    `json:"id_attribute"`
	GroupBaseDN          string    `json:"group_base_dn"`
	GroupFilter          string    `json:"group_filter"`
	GroupMemberAttribute string    `json:"group_member_attribute"`
	Enabled              bool      `json:"enabled"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

func toLDAPSettings(s authsvc.LDAPSettings) LDAPSettings {
	return LDAPSettings{
		URL: s.URL, StartTLS: s.StartTLS, BindDN: s.BindDN, HasBindPassword: len(s.SealedBindPassword) > 0,
		UserBaseDN: s.UserBaseDN, UserFilter: s.UserFilter, UsernameAttribute: s.UsernameAttribute,
		EmailAttribute: s.EmailAttribute, IDAttribute: s.IDAttribute, GroupBaseDN: s.GroupBaseDN,
		GroupFilter: s.GroupFilter, GroupMemberAttribute: s.GroupMemberAttribute, Enabled: s.Enabled,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

// PutLDAPSettingsRequest replaces the settings. Empty optional fields get
// their defaults; bind_password may be left out to keep the stored one.
type PutLDAPSettingsRequest struct {
	URL                  string  `json:"url"`
	StartTLS             bool    `json:"start_tls"`
	BindDN               string  `json:"bind_dn"`
	BindPassword         *string `json:"bind_password"`
	UserBaseDN           string  `json:"user_base_dn"`
	UserFilter           string  `json:"user_filter"`
	UsernameAttribute    string  `json:"username_attribute"`
	EmailAttribute       string  `json:"email_attribute"`
	IDAttribute          string  `json:"id_attribute"`
	GroupBaseDN          string  `json:"group_base_dn"`
	GroupFilter          string  `json:"group_filter"`
	GroupMemberAttribute string  `json:"group_member_attribute"`
	Enabled              *bool   `json:"enabled"`
}

type LDAPGroupMapping struct {
	ID        uuid.UUID    `json:"id"`
	GroupDN   string       `json:"group_dn"`
	TeamID    uuid.UUID    `json:"team_id"`
	TeamName  string       `json:"team_name"`
	Role      authsvc.Role `json:"role"`
	CreatedAt time.Time    `json:"created_at"`
}

func toLDAPGroupMapping(m authsvc.LDAPGroupMapping) LDAPGroupMapping {
	return LDAPGroupMapping{ID: m.ID, GroupDN: m.GroupDN, TeamID: m.TeamID, TeamName: m.TeamName, Role: m.Role, CreatedAt: m.CreatedAt}
}

type CreateLDAPGroupMappingRequest struct {
	GroupDN string    `json:"group_dn"`
	TeamID  uuid.UUID `json:"team_id"`
	Role    string    `json:"role"`
}

func (h *Handler) GetLDAPSettings(w http.ResponseWriter, r *http.Request) {
	s, err := h.deps.LDAPStore.GetLDAPSettings(r.Context())
	if !ldapStoreOK(w, err, "get ldap settings") {
		return
	}
	httpx.JSON(w, http.StatusOK, toLDAPSettings(s))
}

// PutLDAPSettings checks the input, then binds and searches with it
// (FR-23); only settings that work are saved (UC-05 E2).
func (h *Handler) PutLDAPSettings(w http.ResponseWriter, r *http.Request) {
	var req PutLDAPSettingsRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in := authsvc.LDAPSettings{
		URL: req.URL, StartTLS: req.StartTLS, BindDN: req.BindDN, UserBaseDN: req.UserBaseDN,
		UserFilter: req.UserFilter, UsernameAttribute: req.UsernameAttribute, EmailAttribute: req.EmailAttribute,
		IDAttribute: req.IDAttribute, GroupBaseDN: req.GroupBaseDN, GroupFilter: req.GroupFilter,
		GroupMemberAttribute: req.GroupMemberAttribute, Enabled: req.Enabled == nil || *req.Enabled,
	}
	in.ApplyDefaults()
	errs := []error{authsvc.CheckLDAPSettings(in), h.deps.LDAP.CheckTransport(in)}
	if req.BindPassword != nil {
		errs = append(errs, authsvc.CheckBindPassword(*req.BindPassword))
	}
	if err := errors.Join(errs...); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if !h.deps.LDAP.On() {
		httpx.Error(w, http.StatusServiceUnavailable, authsvc.ErrLDAPOff.Error())
		return
	}

	stored, err := h.deps.LDAPStore.GetLDAPSettings(r.Context())
	configured := err == nil
	if !configured && !errors.Is(err, authsvc.ErrLDAPNotConfigured) && !ldapStoreOK(w, err, "get ldap settings") {
		return
	}

	// The stored bind password stays with the connection it was given for:
	// it is reused only while url, start_tls and bind_dn are unchanged, so
	// no request can send it to another server or bind it as someone else
	// (#65 review). This holds when disabling too, or a disabled save could
	// move the URL and a later enabling one send the password there.
	sameConnection := configured && stored.URL == in.URL && stored.StartTLS == in.StartTLS && stored.BindDN == in.BindDN
	if req.BindPassword == nil && !sameConnection {
		msg := "bind_password is required"
		if configured {
			msg = "bind_password is required when url, start_tls or bind_dn change"
		}
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}

	// Disabling needs no working directory: LDAP must be possible to turn
	// off while the directory is down (#65 review).
	var password string
	if in.Enabled {
		if req.BindPassword != nil {
			password = *req.BindPassword
		} else if password, err = h.deps.LDAP.BindPassword(stored); err != nil {
			slog.Error("admin: open ldap bind password", "err", err)
			httpx.Error(w, http.StatusBadRequest, "the stored bind_password cannot be read; send it again")
			return
		}
		if err := h.deps.LDAP.Check(r.Context(), in, password); err != nil {
			httpx.Error(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if req.BindPassword != nil {
		password = *req.BindPassword
	}
	if req.BindPassword != nil {
		sealed, err := h.deps.LDAP.SealBindPassword(password)
		if err != nil {
			slog.Error("admin: seal ldap bind password", "err", err)
			httpx.Error(w, http.StatusInternalServerError, "could not store the bind password")
			return
		}
		in.SealedBindPassword = sealed
	}
	s, err := h.deps.LDAPStore.PutLDAPSettings(r.Context(), in)
	if !ldapStoreOK(w, err, "put ldap settings") {
		return
	}
	h.auditLDAPSettings(r, configured, stored, s, req.BindPassword != nil)
	httpx.JSON(w, http.StatusOK, toLDAPSettings(s))
}

// auditLDAPSettings records a save that changed something: every field that
// differs as {from, to}, and the bind password only as "changed".
func (h *Handler) auditLDAPSettings(r *http.Request, configured bool, before, after authsvc.LDAPSettings, newPassword bool) {
	changes := map[string]any{}
	for name, pair := range map[string][2]any{
		"url": {before.URL, after.URL}, "start_tls": {before.StartTLS, after.StartTLS}, "bind_dn": {before.BindDN, after.BindDN},
		"user_base_dn": {before.UserBaseDN, after.UserBaseDN}, "user_filter": {before.UserFilter, after.UserFilter},
		"username_attribute": {before.UsernameAttribute, after.UsernameAttribute},
		"email_attribute":    {before.EmailAttribute, after.EmailAttribute}, "id_attribute": {before.IDAttribute, after.IDAttribute},
		"group_base_dn": {before.GroupBaseDN, after.GroupBaseDN}, "group_filter": {before.GroupFilter, after.GroupFilter},
		"group_member_attribute": {before.GroupMemberAttribute, after.GroupMemberAttribute},
		"enabled":                {before.Enabled, after.Enabled},
	} {
		if !configured {
			changes[name] = pair[1]
		} else if pair[0] != pair[1] {
			changes[name] = fromTo(pair[0], pair[1])
		}
	}
	if newPassword {
		changes["bind_password"] = "changed" // never the value
	}
	if configured && len(changes) == 0 {
		return
	}
	action := "ldap.settings_update"
	if !configured {
		action = "ldap.settings_create"
	}
	h.audit(r, authsvc.AuditEntry{Action: action, ObjectType: "ldap_settings", ObjectID: "ldap", ObjectName: after.URL, Details: changes})
}

// DeleteLDAPSettings turns LDAP sign-in off and forgets which account
// belongs to which entry. The accounts and the group mappings stay.
func (h *Handler) DeleteLDAPSettings(w http.ResponseWriter, r *http.Request) {
	before, _ := h.deps.LDAPStore.GetLDAPSettings(r.Context())
	if !ldapStoreOK(w, h.deps.LDAPStore.DeleteLDAPSettings(r.Context()), "delete ldap settings") {
		return
	}
	h.audit(r, authsvc.AuditEntry{Action: "ldap.settings_delete", ObjectType: "ldap_settings", ObjectID: "ldap", ObjectName: before.URL})
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ListLDAPGroupMappings(w http.ResponseWriter, r *http.Request) {
	ms, err := h.deps.LDAPStore.ListLDAPGroupMappings(r.Context())
	if !ldapStoreOK(w, err, "list ldap group mappings") {
		return
	}
	out := make([]LDAPGroupMapping, 0, len(ms))
	for _, m := range ms {
		out = append(out, toLDAPGroupMapping(m))
	}
	httpx.JSON(w, http.StatusOK, map[string][]LDAPGroupMapping{"mappings": out})
}

func (h *Handler) CreateLDAPGroupMapping(w http.ResponseWriter, r *http.Request) {
	var req CreateLDAPGroupMappingRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Role == "" {
		req.Role = string(authsvc.RoleMember)
	}
	dn, dnErr := authsvc.NormalizeDN(req.GroupDN)
	role, roleErr := authsvc.ParseTeamRole(req.Role)
	var teamErr error
	if req.TeamID == uuid.Nil {
		teamErr = errors.New("team_id is required")
	}
	if err := errors.Join(dnErr, teamErr, roleErr); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := h.deps.LDAPStore.CreateLDAPGroupMapping(r.Context(), authsvc.LDAPGroupMapping{GroupDN: dn, TeamID: req.TeamID, Role: role})
	if !ldapStoreOK(w, err, "create ldap group mapping") {
		return
	}
	h.audit(r, authsvc.AuditEntry{
		Action: "ldap.mapping_create", ObjectType: "ldap_mapping", ObjectID: m.ID.String(), ObjectName: m.GroupDN,
		Details: map[string]any{"group_dn": m.GroupDN, "team_id": m.TeamID.String(), "team": m.TeamName, "role": m.Role},
	})
	httpx.JSON(w, http.StatusCreated, toLDAPGroupMapping(m))
}

func (h *Handler) DeleteLDAPGroupMapping(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "mapping_id", "mapping not found")
	if !ok {
		return
	}
	// The mapping as it was, for the audit entry; there are few of them.
	var before authsvc.LDAPGroupMapping
	if ms, err := h.deps.LDAPStore.ListLDAPGroupMappings(r.Context()); err == nil {
		for _, m := range ms {
			if m.ID == id {
				before = m
			}
		}
	}
	if !ldapStoreOK(w, h.deps.LDAPStore.DeleteLDAPGroupMapping(r.Context(), id), "delete ldap group mapping") {
		return
	}
	h.audit(r, authsvc.AuditEntry{
		Action: "ldap.mapping_delete", ObjectType: "ldap_mapping", ObjectID: id.String(), ObjectName: before.GroupDN,
		Details: map[string]any{"team": before.TeamName, "role": before.Role},
	})
	w.WriteHeader(http.StatusNoContent)
}

func ldapStoreOK(w http.ResponseWriter, err error, op string) bool {
	switch {
	case errors.Is(err, authsvc.ErrLDAPIDAttributeLocked):
		httpx.Error(w, http.StatusConflict, err.Error())
		return false
	case err == nil:
		return true
	case errors.Is(err, authsvc.ErrLDAPNotConfigured):
		httpx.Error(w, http.StatusNotFound, "LDAP is not configured")
	case errors.Is(err, authsvc.ErrMappingNotFound):
		httpx.Error(w, http.StatusNotFound, "mapping not found")
	case errors.Is(err, authsvc.ErrTeamNotFound):
		httpx.Error(w, http.StatusBadRequest, "team_id: no such team")
	case errors.Is(err, authsvc.ErrMappingExists):
		httpx.Error(w, http.StatusConflict, "this group is already mapped to this team")
	default:
		slog.Error("admin: "+op, "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "the database could not be reached, try again")
	}
	return false
}
