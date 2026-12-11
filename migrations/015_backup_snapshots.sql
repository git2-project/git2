-- backup-svc: snapshots, backup settings and the outbox in the backup_svc schema
-- Contract: git2-deploy proto/backup/v1/backup.proto; design: git2-deploy
-- docs/reports/software-design-platform.md §3.1. The bucket, its
-- credentials and the configured age recipient are not here: they are in
-- git2.yaml, so a restore needs only the bucket and the private key. The
-- source of truth for this file is git2's migrations/. Every statement is
-- idempotent.
CREATE SCHEMA IF NOT EXISTS backup_svc;

-- One backup of the whole instance (backup.v1.Snapshot).
--   request_id:           CreateSnapshot's idempotency key, if the caller
--                         sent one; a retry returns the same row
--   requested_by_user_id: the admin who asked (auth-svc ID); NULL for a
--                         scheduled snapshot. No foreign keys across schemas.
--   dir_name:             the snapshot's directory under backups/ in the
--                         bucket, "<UTC time>_<id>" (snapshot-format.md),
--                         set when it starts; DeleteSnapshot and retention
--                         delete it, so it can only name this row's own
--                         directory
--   recipient:            age public key ("age1...") the archive is
--                         encrypted to; not a secret, and never a private key
--   failure_reason:       a code, set exactly when the snapshot failed;
--                         backup-svc turns it into the sentence admins read.
--                         A code and not the error text, so pg_dump output,
--                         bucket URLs, file paths and SQL never reach the
--                         Console, the events or later dumps (as
--                         ci_svc.jobs.failure_reason)
CREATE TABLE IF NOT EXISTS backup_svc.snapshots (
    id                   UUID        PRIMARY KEY,
    state                TEXT        NOT NULL,
    trigger              TEXT        NOT NULL,
    request_id           UUID,
    requested_by_user_id UUID,
    dir_name             TEXT        NOT NULL DEFAULT '',
    size_bytes           BIGINT      NOT NULL DEFAULT 0,
    repository_count     BIGINT      NOT NULL DEFAULT 0,
    git2_version         TEXT        NOT NULL DEFAULT '',
    recipient            TEXT        NOT NULL DEFAULT '',
    failure_reason       TEXT        NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at           TIMESTAMPTZ,
    finished_at          TIMESTAMPTZ,
    CONSTRAINT snapshots_state_check
        CHECK (state IN ('pending', 'running', 'succeeded', 'failed')),
    CONSTRAINT snapshots_trigger_check
        CHECK (trigger IN ('manual', 'scheduled')),
    -- A manual snapshot names its admin; a scheduled one has none and no
    -- idempotency key.
    CONSTRAINT snapshots_trigger_requester_check CHECK (
        (trigger <> 'manual' OR requested_by_user_id IS NOT NULL)
        AND (trigger <> 'scheduled' OR (requested_by_user_id IS NULL AND request_id IS NULL))
    ),
    CONSTRAINT snapshots_counts_check CHECK (size_bytes >= 0 AND repository_count >= 0),
    -- The regex matches only the 16-character UTC time, e.g. 20261211T020000Z.
    CONSTRAINT snapshots_dir_name_check CHECK (
        dir_name = ''
        OR (substr(dir_name, 1, 16) ~ '^[0-9]{8}T[0-9]{6}Z$'
            AND substr(dir_name, 17) = '_' || id::text)
    ),
    CONSTRAINT snapshots_recipient_check CHECK (recipient = '' OR recipient LIKE 'age1%'),
    CONSTRAINT snapshots_failure_reason_check CHECK (failure_reason IN
        ('', 'database_failure', 'repository_failure', 'archive_failure',
         'bucket_failure', 'timeout', 'interrupted', 'system_failure')),
    CONSTRAINT snapshots_failed_has_reason_check
        CHECK ((state = 'failed') = (failure_reason <> ''))
);

-- CreateSnapshot looks a retry up by its key.
CREATE UNIQUE INDEX IF NOT EXISTS snapshots_request_id_key
    ON backup_svc.snapshots (request_id)
    WHERE request_id IS NOT NULL;

-- At most one snapshot in flight: inserting a second pending or running row
-- fails with a unique violation, which CreateSnapshot answers with ABORTED.
CREATE UNIQUE INDEX IF NOT EXISTS snapshots_one_in_flight_key
    ON backup_svc.snapshots ((TRUE))
    WHERE state IN ('pending', 'running');

-- ListSnapshots: newest first, by created_at then id.
CREATE INDEX IF NOT EXISTS snapshots_created_idx
    ON backup_svc.snapshots (created_at DESC, id DESC);

-- The schedule and retention (backup.v1.BackupSettings). At most one row:
-- singleton is always TRUE and is the primary key, as in auth_svc.setup_token.
--   schedule:        five-field cron in UTC; NULL means the schedule in
--                    git2.yaml (02:00 when it has none), '' turns
--                    scheduled snapshots off. Set by UpdateBackupSettings.
--   retention_count: succeeded snapshots to keep, 1 to 365
CREATE TABLE IF NOT EXISTS backup_svc.backup_settings (
    singleton          BOOLEAN     NOT NULL DEFAULT TRUE,
    schedule           TEXT,
    retention_count    INTEGER     NOT NULL DEFAULT 7,
    updated_by_user_id UUID,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT backup_settings_pkey PRIMARY KEY (singleton),
    CONSTRAINT backup_settings_singleton CHECK (singleton),
    CONSTRAINT backup_settings_retention_check CHECK (retention_count BETWEEN 1 AND 365)
);

INSERT INTO backup_svc.backup_settings DEFAULT VALUES ON CONFLICT (singleton) DO NOTHING;

-- Domain events (backup.v1.* in events.proto), written in the same
-- transaction as the change they describe. A relay delivers pending rows at
-- least once. Same shape as git_svc.outbox.
--   event_id:     lets consumers drop duplicates
--   event_type:   full protobuf message name, e.g. 'backup.v1.SnapshotFinished'
--   payload:      the event message in canonical protobuf JSON
--   published_at: NULL until the relay has delivered the event
CREATE TABLE IF NOT EXISTS backup_svc.outbox (
    id             BIGSERIAL   PRIMARY KEY,
    event_id       UUID        NOT NULL,
    aggregate_type TEXT        NOT NULL,
    aggregate_id   UUID        NOT NULL,
    event_type     TEXT        NOT NULL,
    payload        JSONB       NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ,
    CONSTRAINT outbox_event_id_key UNIQUE (event_id)
);

-- Lets the relay find pending events without scanning delivered ones.
CREATE INDEX IF NOT EXISTS outbox_unpublished_idx
    ON backup_svc.outbox (id)
    WHERE published_at IS NULL;
