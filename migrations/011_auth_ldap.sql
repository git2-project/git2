-- auth-svc: LDAP sign-in settings, LDAP identities, group-to-team mappings
-- Design: docs/design/ldap-v0.md (WBS-4.2, FR-23, FR-24).

-- One directory per instance: id is always TRUE, so the table holds at most
-- one row. bind_password_sealed is the service account's password encrypted
-- with GIT2_SECRET_KEY (internal/secretbox); the key is never stored here.
CREATE TABLE IF NOT EXISTS auth_svc.ldap_settings (
    id                     BOOLEAN      PRIMARY KEY DEFAULT TRUE,
    url                    TEXT         NOT NULL,
    start_tls              BOOLEAN      NOT NULL DEFAULT FALSE,
    bind_dn                TEXT         NOT NULL,
    bind_password_sealed   BYTEA        NOT NULL,
    user_base_dn           TEXT         NOT NULL,
    user_filter            TEXT         NOT NULL,
    username_attribute     TEXT         NOT NULL,
    email_attribute        TEXT         NOT NULL,
    id_attribute           TEXT         NOT NULL,
    group_base_dn          TEXT         NOT NULL DEFAULT '',
    group_filter           TEXT         NOT NULL,
    group_member_attribute TEXT         NOT NULL,
    enabled                BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT ldap_settings_one_row CHECK (id),
    CONSTRAINT ldap_settings_url_scheme CHECK (url ~ '^ldaps?://')
);

-- An LDAP identity is the directory entry's stable id (the id_attribute
-- value, entryUUID by default), linked to one git2 user. dn is where the
-- entry was at the last sign-in, for the admin's information. Removing the
-- settings removes the links, never the users.
CREATE TABLE IF NOT EXISTS auth_svc.ldap_identities (
    subject         TEXT        NOT NULL,
    user_id         UUID        NOT NULL,
    settings_id     BOOLEAN     NOT NULL DEFAULT TRUE,
    dn              TEXT        NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_sign_in_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ldap_identities_pkey PRIMARY KEY (subject),
    CONSTRAINT ldap_identities_user_key UNIQUE (user_id),
    CONSTRAINT ldap_identities_settings_fkey FOREIGN KEY (settings_id)
        REFERENCES auth_svc.ldap_settings (id) ON DELETE CASCADE,
    CONSTRAINT ldap_identities_user_fkey FOREIGN KEY (user_id)
        REFERENCES auth_svc.users (id) ON DELETE RESTRICT
);

-- A member of the LDAP group group_dn is put in team_id with role at each
-- sign-in (FR-24). group_dn is stored normalized (lowercase attribute types
-- and values, no spaces between RDNs) so it compares as a plain string.
CREATE TABLE IF NOT EXISTS auth_svc.ldap_group_mappings (
    id          UUID        PRIMARY KEY,
    group_dn    TEXT        NOT NULL,
    team_id     UUID        NOT NULL,
    role        TEXT        NOT NULL DEFAULT 'member',
    role_scope  TEXT        NOT NULL DEFAULT 'team',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ldap_group_mappings_group_team_key UNIQUE (group_dn, team_id),
    CONSTRAINT ldap_group_mappings_team_fkey FOREIGN KEY (team_id)
        REFERENCES auth_svc.teams (id) ON DELETE CASCADE,
    CONSTRAINT ldap_group_mappings_role_scope_team CHECK (role_scope = 'team'),
    CONSTRAINT ldap_group_mappings_role_fkey FOREIGN KEY (role, role_scope)
        REFERENCES auth_svc.roles (name, scope)
);

-- Memberships the LDAP sync made. Sync changes and removes only these; a
-- membership an admin made (or changed) is never touched by it.
ALTER TABLE auth_svc.team_members
    ADD COLUMN IF NOT EXISTS from_ldap BOOLEAN NOT NULL DEFAULT FALSE;
