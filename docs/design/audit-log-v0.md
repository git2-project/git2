# Audit log v0

Owner: Beste. Scope: WBS-11.2, Requirements Specification FR-68 (and FR-65, FR-100, which ask for their changes to be audited). The wire shape is in [`contracts/admin-api/openapi.yaml`](../../contracts/admin-api/openapi.yaml) (`GET /admin/audit-log`), and Admin shows it at `/admin/audit-log`.

## What is recorded

Every admin action, after it has happened:

| Action | Object | Details |
|---|---|---|
| `setup.first_admin` | the new admin | `email`. The actor is the new admin. |
| `user.create` | the user | `email`, `role` |
| `user.update` | the user | the fields that changed, each `{from, to}` (`email`, `role`) |
| `user.disable`, `user.enable` | the user | `sessions_ended: false` when the account is off but its sessions could not be ended yet; the retry that ends them records `user.disable` with `sessions_ended: true` |
| `team.create` | the team | `description` |
| `team.update` | the team | `name`, `description` as `{from, to}` |
| `team.delete` | the team | |
| `team.member_put` | the team | `user_id`, `username`, `role` (`{from, to}` on a change), `added`; `taken_over_from_ldap` when the admin took over a membership the LDAP sync made. The same role again records nothing |
| `team.member_remove` | the team | `user_id`, `username` |
| `oidc_provider.create` | the provider (slug) | `issuer`, `client_id`, `enabled` |
| `oidc_provider.update` | the provider | the fields that changed as `{from, to}`; `client_secret: "changed"` |
| `oidc_provider.delete` | the provider | `issuer` |
| `ldap.settings_create`, `ldap.settings_update` | `ldap_settings` (named by its URL) | every field on create; the fields that changed as `{from, to}` on update; `bind_password: "changed"` |
| `ldap.settings_delete` | `ldap_settings` | |
| `ldap.mapping_create`, `ldap.mapping_delete` | the mapping (named by its group DN) | `team`, `role` (and `group_dn`, `team_id` on create) |
| `settings.instance_update` | `settings` / `instance` | the fields that changed as `{from, to}` (`name`) |

Backup actions an admin starts are recorded where they enter git2: admin-api (see "For other lanes").

**Rules:**
- **Only a change is an action.** A request that is refused (400, 403, 404, 409) records nothing, and neither does one that changes nothing, such as enabling an active account or setting a role it already has.
- **Never a secret.** No password, token, client secret or bind password is recorded. A new secret is `"changed"`.
- **Who:** the actor's id and username, as they were at that moment. Usernames cannot change in v0, so a search by username finds every action of that person.
- **Where from:** the request id (the same one as in the server log) and the client IP that the gateway saw.

An action name is the object type, a dot, and a verb: `^[a-z][a-z_]*(\.[a-z][a-z_]*)+$`. The table checks it.

## Immutable

`auth_svc.audit_log` (migration `015_auth_audit_log.sql`) is append-only:
- **The API** has a read route and no other: no update or delete endpoint (FR-68's acceptance condition).
- **The database** refuses `UPDATE`, `DELETE` and `TRUNCATE` on the table with a trigger, so a bug or a mistaken SQL session cannot change the log either. This protects against mistakes, not against the database owner, who can disable the trigger. Only dropping the table removes rows, which a restore with `--clean` does on purpose before it loads the backup's rows back.

Rows are never pruned in v0. At a few hundred admin actions a day that is well under a gigabyte a year.

## When writing fails

The entry is written after the action, in its own statement. If that write fails (the database went away between the two), the action stays done, because undoing it would be worse. The request still answers as the action did, and **the whole entry is logged at ERROR** ("audit: write failed; this line is the record"), so it is not lost.

Writing the entry in the same transaction as the change would close that gap. It needs every store method that changes something to take a transaction, which is a larger change than v0 needs, so it is noted here as the known limit.

## Searching (FR-68)

`GET /api/admin/audit-log` needs the `admin` role (`admin:read`). It answers newest first, 50 per page (at most 200), with a `next_page_token`:

| Parameter | |
|---|---|
| `actor` | a username |
| `action` | an action (`user.disable`), or a prefix ending in a dot (`user.` for every user action) |
| `object_type`, `object_id` | what the action was on |
| `from`, `to` | RFC 3339 times; `from` inclusive, `to` exclusive |

Indexes cover the three searches FR-68 names: by time, by actor, and by action (with `text_pattern_ops` for the prefix).

## The Admin page

`/admin/audit-log`, in Admin's menu:
- **The list:** a table, newest first: when, the actor (a link to their account), the action in words ("Disabled user"), what it was on (a link for users), and what changed ("role: user → admin", "client secret changed", "added bob as maintainer"). Under the details are the client IP and the request id, to find the request in the server log.
- **Filters:** the actor's exact username (lowercased), the kind of action (users, teams, OIDC providers, LDAP, setup), and a date range; "To" includes that whole day. They live in the address, so a search can be linked to. "Load more" reads the next page.
- **From a user's page:** "Changes to this account" opens the log for that user; team memberships are actions on the team, and the notice says so. "Actions by …" opens what they did, for every user, since a former admin keeps their past actions.

## Tests

- `admin-api/audit_test.go`:
  - every admin-api write records the right entry, and no-ops and refusals record nothing;
  - no client secret ever reaches the details;
  - a failed write does not fail the request;
  - the filters, paging and validation;
  - there are no write routes, and only admins read.
- `auth-svc/audit_test.go`: the first admin's creation.
- `auth-svc/audit_integration_test.go` runs against Postgres in CI: the filters, order and paging, and that `UPDATE`, `DELETE` and `TRUNCATE` are refused.

## For other lanes

- **Backup (Ceyda):**
  - The table is in `auth_svc`, so the snapshot has it.
  - A restore that empties tables with `TRUNCATE` is refused by the trigger; one that drops and re-creates them (`pg_restore --clean`) works.
  - **Admin-started backup actions** (a manual snapshot, a change of schedule or retention) reach backup-svc through admin-api, which records them like every other admin action.
  - **Retention deletions are system events**, not admin actions. backup-svc already publishes them as `SnapshotDeleted` in `backup_svc.outbox` (#99). backup-svc never writes into `auth_svc`: each service keeps to its own schema.
