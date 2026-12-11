package adminapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	"github.com/google/uuid"
)

// The audit log (FR-68, docs/design/audit-log-v0.md): every admin-api write
// records one entry through h.audit, after it has happened. The log has a
// read route and no other.

// audit records an action of the request's caller. It never fails the
// request; see authsvc.Audit.
func (h *Handler) audit(r *http.Request, e authsvc.AuditEntry) {
	authsvc.Audit(r, h.deps.Audit, e)
}

// fromTo is how details show a change.
func fromTo[T any](from, to T) map[string]any {
	return map[string]any{"from": from, "to": to}
}

// AuditEntry is the contract's AuditEntry.
type AuditEntry struct {
	ID            string         `json:"id"`
	At            time.Time      `json:"at"`
	ActorID       *uuid.UUID     `json:"actor_id"`
	ActorUsername string         `json:"actor_username"`
	Action        string         `json:"action"`
	ObjectType    string         `json:"object_type"`
	ObjectID      string         `json:"object_id"`
	ObjectName    string         `json:"object_name"`
	Details       map[string]any `json:"details"`
	RequestID     string         `json:"request_id"`
	ClientIP      string         `json:"client_ip"`
}

func toAuditEntry(e authsvc.AuditEntry) AuditEntry {
	out := AuditEntry{
		ID: strconv.FormatInt(e.ID, 10), At: e.At, ActorUsername: e.ActorUsername, Action: e.Action,
		ObjectType: e.ObjectType, ObjectID: e.ObjectID, ObjectName: e.ObjectName, Details: e.Details,
		RequestID: e.RequestID, ClientIP: e.ClientIP,
	}
	if e.ActorID != uuid.Nil {
		id := e.ActorID
		out.ActorID = &id
	}
	if out.Details == nil {
		out.Details = map[string]any{}
	}
	return out
}

type AuditPage struct {
	Entries       []AuditEntry `json:"entries"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

const (
	defaultAuditPageSize = 50
	maxAuditPageSize     = 200
)

// ListAuditLog answers GET /admin/audit-log: newest first, filtered by
// actor (username), action (exact, or a prefix ending in "."), object, and
// time.
func (h *Handler) ListAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := authsvc.AuditQuery{
		Actor: q.Get("actor"), Action: q.Get("action"),
		ObjectType: q.Get("object_type"), ObjectID: q.Get("object_id"),
		Limit: defaultAuditPageSize,
	}
	var errs []error
	errs = append(errs, authsvc.CheckAuditAction(query.Action))
	for name, dst := range map[string]*time.Time{"from": &query.From, "to": &query.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				errs = append(errs, errors.New(name+" must be an RFC 3339 time, such as 2026-12-01T00:00:00Z"))
				continue
			}
			*dst = t
		}
	}
	if v := q.Get("page_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxAuditPageSize {
			errs = append(errs, errors.New("page_size must be 1-"+strconv.Itoa(maxAuditPageSize)))
		} else {
			query.Limit = n
		}
	}
	if v := q.Get("page_token"); v != "" {
		before, err := authsvc.ParseAuditPageToken(v)
		if err != nil {
			errs = append(errs, err)
		}
		query.Before = before
	}
	if err := errors.Join(errs...); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.deps.Audit == nil {
		httpx.JSON(w, http.StatusOK, AuditPage{Entries: []AuditEntry{}})
		return
	}

	want := query.Limit
	query.Limit++ // one more tells whether there is a next page
	entries, err := h.deps.Audit.ListAudit(r.Context(), query)
	if err != nil {
		slog.Error("admin: list audit log", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "could not read the audit log, try again")
		return
	}
	page := AuditPage{Entries: make([]AuditEntry, 0, min(len(entries), want))}
	if len(entries) > want {
		entries = entries[:want]
		page.NextPageToken = authsvc.AuditPageToken(entries[len(entries)-1].ID)
	}
	for _, e := range entries {
		page.Entries = append(page.Entries, toAuditEntry(e))
	}
	httpx.JSON(w, http.StatusOK, page)
}
