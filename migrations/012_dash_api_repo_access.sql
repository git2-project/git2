-- dash-api: repository visibility and access grants in the dash_api schema
-- Design: docs/design/repo-access-v0.md. dash-api owns these tables; git-svc
-- and auth-svc never read them. There are no foreign keys into git_svc or
-- auth_svc, because each service owns its own schema. Every statement is
-- idempotent.

CREATE SCHEMA IF NOT EXISTS dash_api;

-- One row per repository dash-api created. repo_id and owner_id are
-- git-svc's; lower_name is the repository name lower-cased, so another
-- owner's list can be read and paged here, by name, with the access rule in
-- the query. git.v1 has no rename or transfer, so owner_id and lower_name
-- never change. A repository without a row counts as private. lower_name
-- sorts byte-wise (COLLATE "C"), as git-svc sorts the owner's own list, so
-- both lists come out in the same order whatever the database collation.
CREATE TABLE IF NOT EXISTS dash_api.repositories (
    repo_id    UUID        PRIMARY KEY,
    owner_id   UUID        NOT NULL,
    lower_name TEXT        COLLATE "C" NOT NULL,
    visibility TEXT        NOT NULL DEFAULT 'private',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT repositories_visibility_check CHECK (visibility IN ('private', 'internal')),
    CONSTRAINT repositories_lower_name_check CHECK (lower_name <> '' AND lower_name = lower(lower_name)),
    -- Also the index of the list: WHERE owner_id = $1 AND lower_name > $2.
    CONSTRAINT repositories_owner_name_key   UNIQUE (owner_id, lower_name)
);

-- A grant goes either to one user or to one team, never both.
CREATE TABLE IF NOT EXISTS dash_api.repository_grants (
    id         UUID        PRIMARY KEY,
    repo_id    UUID        NOT NULL REFERENCES dash_api.repositories (repo_id) ON DELETE CASCADE,
    user_id    UUID,
    team_id    UUID,
    level      TEXT        NOT NULL,
    granted_by UUID        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT repository_grants_level_check   CHECK (level IN ('read', 'write', 'maintain')),
    CONSTRAINT repository_grants_subject_check CHECK ((user_id IS NULL) <> (team_id IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS repository_grants_user_uq
    ON dash_api.repository_grants (repo_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS repository_grants_team_uq
    ON dash_api.repository_grants (repo_id, team_id) WHERE team_id IS NOT NULL;
-- "Which repositories can this user or team see?"
CREATE INDEX IF NOT EXISTS repository_grants_user_idx ON dash_api.repository_grants (user_id);
CREATE INDEX IF NOT EXISTS repository_grants_team_idx ON dash_api.repository_grants (team_id);
