package authsvc

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// LDAP sign-in (FR-23, FR-24, UC-06 A2, docs/design/ldap-v0.md): the user
// sends their directory username and password; git2 binds as them, finds or
// creates their account, syncs their teams from their groups, and answers
// like a password sign-in.

// LDAPSignInStore is what LDAP sign-in needs from persistence.
// PostgresStore implements it.
type LDAPSignInStore interface {
	GetLDAPSettings(ctx context.Context) (LDAPSettings, error)
	FindUserByLDAPSubject(ctx context.Context, subject string) (User, error)
	LinkLDAPIdentity(ctx context.Context, subject string, userID uuid.UUID, dn string) error
	CreateUserWithLDAPIdentity(ctx context.Context, u User, subject, dn string) (User, error)
	TouchLDAPIdentity(ctx context.Context, subject, dn string) error
	// SyncLDAPTeams makes the user's LDAP-made team memberships follow
	// groupDNs. With complete false (the group list was cut short) it only
	// adds memberships and leaves existing ones as they are.
	SyncLDAPTeams(ctx context.Context, userID uuid.UUID, groupDNs []string, complete bool) error
}

type LDAPLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LDAPStatusResponse struct {
	Enabled bool `json:"enabled"`
}

// The limits of what a sign-in may send; directories allow long values,
// but not this long.
const (
	maxLDAPUsername = 256
	maxLDAPPassword = 1024
)

// errLDAPEmailInUse: the entry's email belongs to an account that is
// already linked to another directory entry.
var errLDAPEmailInUse = errors.New("the email of your directory entry belongs to another git2 account; ask an administrator")

// errLDAPAdminEmail: the entry's email belongs to an admin account, which is
// never linked automatically. Anyone who can set their own mail attribute
// in the directory could otherwise take the admin role over.
var errLDAPAdminEmail = errors.New("the email of your directory entry belongs to an administrator account, which is never linked automatically; sign in with its password")

// errLDAPPasswordAccount: the entry's email belongs to an account with a
// password, which is never linked automatically (#65 review). Whoever set
// that password, possibly someone who registered the address before its
// owner's first LDAP sign-in, would keep signing in with it and would get
// the entry's teams and their repositories from the sync.
var errLDAPPasswordAccount = errors.New("the email of your directory entry belongs to a git2 account with a password; sign in with that password")

// LDAP failures per username: a few wrong passwords from anyone who can
// reach the sign-in page must not get the person locked out at the
// directory, which often locks an account after a handful of failed binds
// (#65 review). Past the limit the answer is 429, without a bind.
const (
	ldapFailLimit  = 5
	ldapFailWindow = 15 * time.Minute
)

// LDAPStatus tells the sign-in page whether to show the LDAP form.
func (h *Handler) LDAPStatus(w http.ResponseWriter, r *http.Request) {
	_, ok, err := h.ldapSettings(r.Context())
	if err != nil {
		slog.Error("ldap: read settings", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not read sign-in settings, try again")
		return
	}
	httpx.JSON(w, http.StatusOK, LDAPStatusResponse{Enabled: ok})
}

// LDAPLogin signs a user in with their directory credentials.
func (h *Handler) LDAPLogin(w http.ResponseWriter, r *http.Request) {
	var req LDAPLoginRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		httpx.Error(w, http.StatusBadRequest, "username and password are required")
		return
	}
	if len(req.Username) > maxLDAPUsername || len(req.Password) > maxLDAPPassword {
		httpx.Error(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	s, ok, err := h.ldapSettings(r.Context())
	if err != nil {
		slog.Error("ldap: read settings", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
		return
	}
	if !ok {
		httpx.Error(w, http.StatusNotFound, "LDAP sign-in is not enabled")
		return
	}

	failKey := "ldap-fail:" + strings.ToLower(req.Username)
	if h.ldapFailures(r.Context(), failKey) >= ldapFailLimit {
		w.Header().Set("Retry-After", strconv.Itoa(int(ldapFailWindow.Seconds())))
		httpx.Error(w, http.StatusTooManyRequests, "too many failed sign-ins for this username; try again later")
		return
	}

	du, err := h.deps.LDAP.Authenticate(r.Context(), s, req.Username, req.Password)
	var entryErr *LDAPEntryError
	switch {
	case errors.Is(err, ErrLDAPBadCredentials):
		h.countLDAPFailure(r.Context(), failKey)
		httpx.Error(w, http.StatusUnauthorized, "invalid credentials")
		return
	case errors.As(err, &entryErr):
		httpx.Error(w, http.StatusForbidden, entryErr.Error())
		return
	case err != nil:
		// UC-06 E2: password sign-in keeps working.
		slog.Warn("ldap: directory unavailable", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, ErrLDAPUnavailable.Error())
		return
	}

	h.clearLDAPFailures(r.Context(), failKey)

	u, err := h.resolveLDAPUser(r.Context(), du)
	switch {
	case errors.Is(err, errLDAPEmailInUse), errors.Is(err, errLDAPAdminEmail), errors.Is(err, errLDAPPasswordAccount):
		httpx.Error(w, http.StatusConflict, err.Error())
		return
	case errors.As(err, &entryErr):
		httpx.Error(w, http.StatusForbidden, entryErr.Error())
		return
	case err != nil:
		slog.Error("ldap: resolve account", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
		return
	}
	if !u.IsActive {
		httpx.Error(w, http.StatusForbidden, "account is disabled")
		return
	}
	// Teams follow the directory at every sign-in (FR-24). Without groups
	// configured there is nothing to follow, and admin-made teams stay.
	if s.GroupBaseDN != "" {
		if err := h.deps.LDAPStore.SyncLDAPTeams(r.Context(), u.ID, du.Groups, du.GroupsComplete); err != nil {
			slog.Error("ldap: sync teams", "err", err)
			httpx.Error(w, http.StatusServiceUnavailable, "could not sign in, try again")
			return
		}
	}
	h.issueSession(w, r, u)
}

// ldapFailures reads the username's failure count. Like the other limits it
// fails open: a Redis fault counts as none.
func (h *Handler) ldapFailures(ctx context.Context, key string) int64 {
	if h.deps.Redis == nil {
		return 0
	}
	n, err := h.deps.Redis.Get(ctx, key).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		slog.Warn("ldap failure limit: redis", "err", err)
	}
	return n
}

// countLDAPFailure counts a wrong password or unknown username only, never
// a directory outage, so an outage does not fill the counter.
func (h *Handler) countLDAPFailure(ctx context.Context, key string) {
	if h.deps.Redis == nil {
		return
	}
	pipe := h.deps.Redis.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, ldapFailWindow)
	if _, err := pipe.Exec(ctx); err != nil {
		slog.Warn("ldap failure limit: redis", "err", err)
	}
}

func (h *Handler) clearLDAPFailures(ctx context.Context, key string) {
	if h.deps.Redis == nil {
		return
	}
	if err := h.deps.Redis.Del(ctx, key).Err(); err != nil {
		slog.Warn("ldap failure limit: redis", "err", err)
	}
}

// ldapSettings returns the settings when LDAP sign-in is on: configured,
// enabled, and GIT2_SECRET_KEY set.
func (h *Handler) ldapSettings(ctx context.Context) (LDAPSettings, bool, error) {
	if h.deps.LDAPStore == nil || !h.deps.LDAP.On() {
		return LDAPSettings{}, false, nil
	}
	s, err := h.deps.LDAPStore.GetLDAPSettings(ctx)
	if errors.Is(err, ErrLDAPNotConfigured) {
		return LDAPSettings{}, false, nil
	}
	if err != nil {
		return LDAPSettings{}, false, err
	}
	return s, s.Enabled, nil
}

// resolveLDAPUser finds the account of a directory entry
// (docs/design/ldap-v0.md, "Which account an entry belongs to"):
//
//  1. a linked entry: its account;
//  2. an account with the entry's email and no password: link the entry to
//     it. The admin chose to trust this directory, so its addresses count
//     as verified. Refused instead: an account already linked to another
//     entry; an admin account, since one wrong mail attribute must not hand
//     out the admin role; and an account with a password, since whoever set
//     it would keep signing in with it and get the entry's teams;
//  3. otherwise: create an account and link it.
func (h *Handler) resolveLDAPUser(ctx context.Context, du DirectoryUser) (User, error) {
	store := h.deps.LDAPStore
	u, err := store.FindUserByLDAPSubject(ctx, du.Subject)
	if err == nil {
		if err := store.TouchLDAPIdentity(ctx, du.Subject, du.DN); err != nil {
			slog.Warn("ldap: touch identity", "err", err)
		}
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return User{}, err
	}

	email := normalizeEmail(du.Email)
	if validateEmail(email) != nil {
		return User{}, &LDAPEntryError{msg: "your directory entry has no valid email address; ask an administrator"}
	}
	existing, err := h.deps.Users.FindByEmail(ctx, email)
	switch {
	case err == nil:
		if existing.Role == RoleAdmin {
			slog.Warn("ldap: entry email matches an admin account; not linked", "dn", du.DN, "user_id", existing.ID)
			return User{}, errLDAPAdminEmail
		}
		if existing.PasswordHash != "" {
			slog.Info("ldap: entry email matches an account with a password; not linked", "dn", du.DN, "user_id", existing.ID)
			return User{}, errLDAPPasswordAccount
		}
		switch err := store.LinkLDAPIdentity(ctx, du.Subject, existing.ID, du.DN); {
		case err == nil:
			return existing, nil
		case errors.Is(err, ErrIdentityTaken):
			// The account is linked to another entry, or a concurrent
			// first sign-in just linked this one.
			if u, err := store.FindUserByLDAPSubject(ctx, du.Subject); err == nil && u.ID == existing.ID {
				return u, nil
			}
			return User{}, errLDAPEmailInUse
		default:
			return User{}, err
		}
	case !errors.Is(err, ErrNotFound):
		return User{}, err
	}

	for _, name := range usernameCandidates(du.Username, email) {
		// No password: the account signs in through the directory.
		created, err := store.CreateUserWithLDAPIdentity(ctx, User{
			Email: email, Username: name, IsActive: true, Role: RoleUser,
		}, du.Subject, du.DN)
		switch {
		case err == nil:
			return created, nil
		case errors.Is(err, ErrUsernameExists):
			continue
		case errors.Is(err, ErrIdentityTaken):
			// A concurrent first sign-in of the same entry won.
			return store.FindUserByLDAPSubject(ctx, du.Subject)
		case errors.Is(err, ErrEmailExists):
			// A concurrent first sign-in of the same entry may have won:
			// its user insert came first, so this one hit the email.
			if u, err := store.FindUserByLDAPSubject(ctx, du.Subject); err == nil {
				return u, nil
			}
			return User{}, errLDAPEmailInUse
		default:
			return User{}, err
		}
	}
	return User{}, errors.New("no free username for " + email)
}
