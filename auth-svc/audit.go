package authsvc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The audit log (FR-68, docs/design/audit-log-v0.md): every admin action,
// append-only, searchable by actor, action and time. auth_svc.audit_log
// (015_auth_audit_log.sql) refuses UPDATE, DELETE and TRUNCATE.

// AuditEntry is one row. Details holds what changed, never a secret.
type AuditEntry struct {
	ID            int64
	At            time.Time
	ActorID       uuid.UUID // uuid.Nil: no signed-in actor
	ActorUsername string
	Action        string // "user.disable": object type, a dot, the verb
	ObjectType    string
	ObjectID      string
	ObjectName    string
	Details       map[string]any
	RequestID     string
	ClientIP      string
}

// AuditQuery filters the log. Empty fields do not filter. Action ending in
// "." is a prefix ("user." is every user action); otherwise it is exact.
type AuditQuery struct {
	Actor      string // username
	Action     string
	ObjectType string
	ObjectID   string
	From, To   time.Time // From inclusive, To exclusive; zero: open
	Before     int64     // the page token: only ids below it; 0: from the newest
	Limit      int
}

// AuditStore writes and reads the log. PostgresStore implements it.
type AuditStore interface {
	RecordAudit(ctx context.Context, e AuditEntry) error
	ListAudit(ctx context.Context, q AuditQuery) ([]AuditEntry, error)
}

var (
	auditActionPattern = regexp.MustCompile(`^[a-z][a-z_]*(\.[a-z][a-z_]*)+$`)
	// auditPrefixPattern is an action filter before its final ".".
	auditPrefixPattern = regexp.MustCompile(`^[a-z][a-z_]*(\.[a-z][a-z_]*)*$`)
)

// RecordAudit appends e. The id and time come from the database.
func (s *PostgresStore) RecordAudit(ctx context.Context, e AuditEntry) error {
	if !auditActionPattern.MatchString(e.Action) {
		return fmt.Errorf("audit: bad action %q", e.Action)
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit: details: %w", err)
	}
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		actor = &e.ActorID
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO auth_svc.audit_log (actor_id, actor_username, action, object_type, object_id, object_name,
			details, request_id, client_ip)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		actor, e.ActorUsername, e.Action, e.ObjectType, e.ObjectID, e.ObjectName, raw, e.RequestID, e.ClientIP)
	if err != nil {
		return fmt.Errorf("audit: insert: %w", err)
	}
	return nil
}

// ListAudit returns the entries that match q, newest first.
func (s *PostgresStore) ListAudit(ctx context.Context, q AuditQuery) ([]AuditEntry, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if q.Actor != "" {
		where = append(where, "actor_username = "+arg(q.Actor))
	}
	switch {
	case strings.HasSuffix(q.Action, "."):
		// text_pattern_ops index; the pattern is safe: actions are
		// [a-z_.], and the caller checked that.
		where = append(where, "action LIKE "+arg(q.Action+"%"))
	case q.Action != "":
		where = append(where, "action = "+arg(q.Action))
	}
	if q.ObjectType != "" {
		where = append(where, "object_type = "+arg(q.ObjectType))
	}
	if q.ObjectID != "" {
		where = append(where, "object_id = "+arg(q.ObjectID))
	}
	if !q.From.IsZero() {
		where = append(where, "at >= "+arg(q.From))
	}
	if !q.To.IsZero() {
		where = append(where, "at < "+arg(q.To))
	}
	if q.Before > 0 {
		where = append(where, "id < "+arg(q.Before))
	}
	sql := `SELECT id, at, actor_id, actor_username, action, object_type, object_id, object_name, details, request_id, client_ip
		FROM auth_svc.audit_log`
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY id DESC LIMIT " + arg(q.Limit)

	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("audit: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AuditEntry, error) {
		var e AuditEntry
		var actor *uuid.UUID
		var raw []byte
		if err := row.Scan(&e.ID, &e.At, &actor, &e.ActorUsername, &e.Action, &e.ObjectType, &e.ObjectID,
			&e.ObjectName, &raw, &e.RequestID, &e.ClientIP); err != nil {
			return AuditEntry{}, err
		}
		if actor != nil {
			e.ActorID = *actor
		}
		if err := json.Unmarshal(raw, &e.Details); err != nil {
			return AuditEntry{}, err
		}
		return e, nil
	})
	if err != nil {
		return nil, fmt.Errorf("audit: list: %w", err)
	}
	return out, nil
}

// CheckAuditAction validates an action filter: an action, or a prefix that
// ends in ".".
func CheckAuditAction(s string) error {
	if s == "" || auditActionPattern.MatchString(s) {
		return nil
	}
	if p := strings.TrimSuffix(s, "."); p != s && auditPrefixPattern.MatchString(p) {
		return nil
	}
	return &InputError{msg: "action must be an action such as user.disable, or a prefix ending in a dot, such as user."}
}

// AuditPageToken and ParseAuditPageToken turn the last id of a page into an
// opaque token and back.
func AuditPageToken(lastID int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte("a1." + strconv.FormatInt(lastID, 10)))
}

func ParseAuditPageToken(tok string) (int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err == nil {
		if n, ok := strings.CutPrefix(string(raw), "a1."); ok {
			if id, err := strconv.ParseInt(n, 10, 64); err == nil && id > 0 {
				return id, nil
			}
		}
	}
	return 0, &InputError{msg: "invalid page_token"}
}

// Audit records one action of the request's caller. It never fails the
// request: the action has already happened when it is called. A row that
// cannot be written is logged in full at ERROR instead, so it is not lost
// (docs/design/audit-log-v0.md, "When writing fails").
func Audit(r *http.Request, store AuditStore, e AuditEntry) {
	if e.ActorID == uuid.Nil {
		if u, ok := Caller(r.Context()); ok {
			e.ActorID, e.ActorUsername = u.ID, u.Username
		} else {
			e.ActorID = UserID(r.Context())
		}
	}
	e.RequestID = middleware.GetReqID(r.Context())
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		e.ClientIP = host
	} else {
		e.ClientIP = r.RemoteAddr
	}
	if store == nil {
		return
	}
	// The request's context may already be cancelled by a client that went
	// away; the row is written anyway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := store.RecordAudit(ctx, e); err != nil {
		details, _ := json.Marshal(e.Details)
		slog.Error("audit: write failed; this line is the record",
			"err", err, "action", e.Action, "actor_id", e.ActorID, "actor", e.ActorUsername,
			"object_type", e.ObjectType, "object_id", e.ObjectID, "object_name", e.ObjectName,
			"details", string(details), "request_id", e.RequestID, "client_ip", e.ClientIP)
	}
}

var callerKey = &ctxKey{"caller"}

// Caller returns the user RequirePermission loaded for this request.
func Caller(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(callerKey).(User)
	return u, ok
}
