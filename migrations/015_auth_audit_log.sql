-- auth-svc: the audit log of admin actions (FR-68), append-only, in the auth_svc schema
-- Design: docs/design/audit-log-v0.md (WBS-11.2).

-- One row per admin action. actor_username is kept with the row, as it was
-- when the action happened, so the log reads and searches without a join;
-- usernames cannot change in v0 anyway. actor_id is NULL only for actions
-- without a signed-in actor. object_id and object_name say what the action
-- was on (a user id and username, a team id and name, ...). details holds
-- what changed, never a secret: a new client secret is "changed", not its
-- value. request_id and client_ip tie the row to the server log.
CREATE TABLE IF NOT EXISTS auth_svc.audit_log (
    id             BIGINT       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at             TIMESTAMPTZ  NOT NULL DEFAULT now(),
    actor_id       UUID,
    actor_username TEXT         NOT NULL DEFAULT '',
    action         TEXT         NOT NULL,
    object_type    TEXT         NOT NULL,
    object_id      TEXT         NOT NULL DEFAULT '',
    object_name    TEXT         NOT NULL DEFAULT '',
    details        JSONB        NOT NULL DEFAULT '{}'::jsonb,
    request_id     TEXT         NOT NULL DEFAULT '',
    client_ip      TEXT         NOT NULL DEFAULT '',
    CONSTRAINT audit_log_action_rule CHECK (action ~ '^[a-z][a-z_]*(\.[a-z][a-z_]*)+$'),
    CONSTRAINT audit_log_details_object CHECK (jsonb_typeof(details) = 'object')
);

-- The searches of GET /admin/audit-log: newest first, by actor, by action.
CREATE INDEX IF NOT EXISTS audit_log_at_idx ON auth_svc.audit_log (at DESC, id DESC);
CREATE INDEX IF NOT EXISTS audit_log_actor_idx ON auth_svc.audit_log (actor_username, id DESC);
CREATE INDEX IF NOT EXISTS audit_log_action_idx ON auth_svc.audit_log (action text_pattern_ops, id DESC);

-- Append-only (FR-68: immutable). No API updates or deletes a row, and the
-- database refuses it too, so a bug or a stray SQL session cannot either.
CREATE OR REPLACE FUNCTION auth_svc.audit_log_append_only() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'auth_svc.audit_log is append-only' USING ERRCODE = 'insufficient_privilege';
END;
$$;

DROP TRIGGER IF EXISTS audit_log_no_update_delete ON auth_svc.audit_log;
CREATE TRIGGER audit_log_no_update_delete BEFORE UPDATE OR DELETE ON auth_svc.audit_log
    FOR EACH ROW EXECUTE FUNCTION auth_svc.audit_log_append_only();
DROP TRIGGER IF EXISTS audit_log_no_truncate ON auth_svc.audit_log;
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON auth_svc.audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION auth_svc.audit_log_append_only();
