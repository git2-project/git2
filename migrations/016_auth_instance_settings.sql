-- auth-svc: instance settings an admin edits in Admin (FR-65), one row per section, in the auth_svc schema
-- Design: docs/design/instance-settings-v0.md (WBS-11.1).

-- A section is a JSON object of settings that go together: "instance" (the
-- instance name) now. Settings a service acts on (backup schedule and
-- retention, runner settings) live with that service, not here. auth-svc
-- validates each section's fields in Go; a section without a row has its
-- defaults. What only the operator may change (GIT2_EXTERNAL_URL, the
-- backup destination and age key) stays in git2.yaml and the environment,
-- never here. Every change is in the audit log too (FR-68); updated_by is
-- who made the last one.
CREATE TABLE IF NOT EXISTS auth_svc.instance_settings (
    section    TEXT        PRIMARY KEY,
    value      JSONB       NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID,
    CONSTRAINT instance_settings_section_known CHECK (section IN ('instance')),
    CONSTRAINT instance_settings_value_object CHECK (jsonb_typeof(value) = 'object')
);
