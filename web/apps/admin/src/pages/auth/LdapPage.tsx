import {
  ApiError,
  createLdapGroupMapping,
  deleteLdapGroupMapping,
  deleteLdapSettings,
  getLdapSettings,
  listLdapGroupMappings,
  listTeams,
  putLdapSettings,
  type LdapGroupMapping,
  type LdapSettings,
  type PutLdapSettingsRequest,
  type TeamRole,
} from "@git2/api";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { ErrorView, Loading } from "../../components/Status";
import { errorText } from "../../lib/errors";
import { fullDate, timeAgo } from "../../lib/format";

// ldapErrorText is errorText, plus the one 503 an admin can act on: LDAP is
// off until the operator sets GIT2_SECRET_KEY.
export function ldapErrorText(err: unknown): string {
  if (err instanceof ApiError && err.status === 503 && err.message.includes("GIT2_SECRET_KEY")) {
    return "LDAP sign-in is off on this instance: the operator has to set GIT2_SECRET_KEY in git2.yaml and restart git2.";
  }
  return errorText(err, "LDAP is not configured.");
}

// The defaults of admin-api (PutLdapSettingsRequest), which fit OpenLDAP.
export const ldapDefaults = {
  user_filter: "(objectClass=person)",
  username_attribute: "uid",
  email_attribute: "mail",
  id_attribute: "entryUUID",
  group_filter: "(|(objectClass=groupOfNames)(objectClass=group))",
  group_member_attribute: "member",
};

type Saved = "saved" | "disabled" | null;

// LdapPage is Admin → Authentication → LDAP (WBS-4.1, FR-22–FR-24, UC-05):
// the directory settings, which git2 checks before saving, turning LDAP off
// or forgetting it, and which directory groups put people in which teams.
export function LdapPage() {
  // undefined while loading, null when LDAP is not configured.
  const [settings, setSettings] = useState<LdapSettings | null | undefined>(undefined);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [saved, setSaved] = useState<Saved>(null);
  const [reload, setReload] = useState(0);
  const refresh = useCallback(() => setReload((n) => n + 1), []);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    getLdapSettings(ctrl.signal).then(setSettings, (err: unknown) => {
      if (!ctrl.signal.aborted) setLoadError(err);
    });
    return () => ctrl.abort();
  }, [reload]);

  // save sends the settings; after a fault they are read again, since they
  // may have been saved.
  async function save(body: PutLdapSettingsRequest): Promise<string | null> {
    setSaved(null);
    try {
      const s = await putLdapSettings(body);
      setSettings(s);
      setSaved(s.enabled ? "saved" : "disabled");
      return null;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) refresh();
      return ldapErrorText(err);
    }
  }

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/authentication">Authentication</Link>
        </p>
        <h1>
          LDAP{" "}
          {settings && (
            <span className={settings.enabled ? "admin-status" : "admin-status admin-status-off"}>
              {settings.enabled ? "Enabled" : "Disabled"}
            </span>
          )}
        </h1>
        <p className="g2-muted">
          People sign in with their directory username and password; a first sign-in creates their account.
          {settings && (
            <>
              {" "}
              Changed <span title={fullDate(settings.updated_at)}>{timeAgo(settings.updated_at)}</span>.
            </>
          )}
        </p>
      </header>

      {saved === "saved" && (
        <p className="g2-notice" role="status">
          Saved. git2 signed in to the directory and searched it.
        </p>
      )}
      {saved === "disabled" && (
        <p className="g2-notice" role="status">
          Saved. LDAP sign-in is off; the directory was not checked.
        </p>
      )}
      {loadError !== null && <ErrorView error={loadError} />}
      {settings === undefined && loadError === null && <Loading />}
      {settings !== undefined && (
        <>
          {/* The key resets the form when the saved settings change under it. */}
          <SettingsForm key={settings?.updated_at ?? "new"} settings={settings} save={save} />
          {settings && (
            <DeleteSettings
              onDeleted={() => {
                setSaved(null);
                setSettings(null);
              }}
            />
          )}
        </>
      )}
      <GroupMappings settings={settings ?? null} />
    </section>
  );
}

function SettingsForm({
  settings: s,
  save,
}: {
  settings: LdapSettings | null;
  save: (body: PutLdapSettingsRequest) => Promise<string | null>;
}) {
  const [url, setUrl] = useState(s?.url ?? "");
  const [startTls, setStartTls] = useState(s?.start_tls ?? false);
  const [bindDn, setBindDn] = useState(s?.bind_dn ?? "");
  const [password, setPassword] = useState("");
  const [userBaseDn, setUserBaseDn] = useState(s?.user_base_dn ?? "");
  const [userFilter, setUserFilter] = useState(s?.user_filter ?? ldapDefaults.user_filter);
  const [usernameAttr, setUsernameAttr] = useState(s?.username_attribute ?? ldapDefaults.username_attribute);
  const [emailAttr, setEmailAttr] = useState(s?.email_attribute ?? ldapDefaults.email_attribute);
  const [idAttr, setIdAttr] = useState(s?.id_attribute ?? ldapDefaults.id_attribute);
  const [groupBaseDn, setGroupBaseDn] = useState(s?.group_base_dn ?? "");
  const [groupFilter, setGroupFilter] = useState(s?.group_filter ?? ldapDefaults.group_filter);
  const [memberAttr, setMemberAttr] = useState(s?.group_member_attribute ?? ldapDefaults.group_member_attribute);
  const [enabled, setEnabled] = useState(s?.enabled ?? true);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // The stored bind password is kept only for the same server and account
  // (admin-api refuses otherwise, so it never goes anywhere else).
  const sameConnection = s !== null && url.trim() === s.url && startTls === s.start_tls && bindDn.trim() === s.bind_dn;
  const passwordNeeded = !sameConnection || !s.has_bind_password;
  const complete = url.trim() !== "" && bindDn.trim() !== "" && userBaseDn.trim() !== "";

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!complete) return;
    if (passwordNeeded && password === "") {
      setError(
        s
          ? "Type the bind password: it is needed again when the URL, StartTLS or the bind DN change."
          : "Type the bind password.",
      );
      return;
    }
    const body: PutLdapSettingsRequest = {
      url: url.trim(),
      start_tls: startTls,
      bind_dn: bindDn.trim(),
      user_base_dn: userBaseDn.trim(),
      user_filter: userFilter.trim(),
      username_attribute: usernameAttr.trim(),
      email_attribute: emailAttr.trim(),
      id_attribute: idAttr.trim(),
      group_base_dn: groupBaseDn.trim(),
      group_filter: groupFilter.trim(),
      group_member_attribute: memberAttr.trim(),
      enabled,
    };
    if (password !== "") body.bind_password = password;
    setSaving(true);
    setError(null);
    const err = await save(body);
    // On success the page remounts this form with the saved values.
    if (err) {
      setError(err);
      setSaving(false);
    }
  }

  return (
    <form className="admin-card admin-form" onSubmit={onSubmit} noValidate aria-label="LDAP settings">
      <h2>{s ? "Settings" : "Set up LDAP"}</h2>
      <p className="g2-muted">
        Before saving, git2 signs in as the bind DN and searches for users{" "}
        {groupBaseDn.trim() ? "and groups " : ""}once. If a step fails, nothing is saved and the reason is shown.
      </p>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}

      <h3>Connection</h3>
      <div className="admin-field">
        <label htmlFor="ldap-url">Server URL</label>
        <input
          id="ldap-url"
          type="url"
          spellCheck={false}
          placeholder="ldaps://ldap.example.org"
          maxLength={2048}
          value={url}
          onChange={(e) => setUrl(e.target.value)}
        />
        <p className="g2-muted admin-hint">
          <code>ldaps://</code>, or <code>ldap://</code> with StartTLS. Plain <code>ldap://</code> works only for
          localhost, or on an instance not running in production.
        </p>
      </div>
      <label className="admin-check">
        <input type="checkbox" checked={startTls} onChange={(e) => setStartTls(e.target.checked)} /> Upgrade an{" "}
        <code>ldap://</code> connection with StartTLS
      </label>
      <div className="admin-field">
        <label htmlFor="ldap-bind-dn">Bind DN</label>
        <input
          id="ldap-bind-dn"
          spellCheck={false}
          placeholder="cn=git2,ou=services,dc=example,dc=org"
          maxLength={1024}
          value={bindDn}
          onChange={(e) => setBindDn(e.target.value)}
        />
        <p className="g2-muted admin-hint">The service account git2 searches the directory with. Read access is enough.</p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-bind-password">{s?.has_bind_password ? "New bind password" : "Bind password"}</label>
        <input
          id="ldap-bind-password"
          type="password"
          autoComplete="new-password"
          maxLength={1024}
          placeholder={passwordNeeded ? "Required" : "Leave empty to keep the stored one"}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <p className="g2-muted admin-hint">
          Stored encrypted, and never shown again.
          {s && " Needed again when the URL, StartTLS or the bind DN change."}
        </p>
      </div>

      <h3>Users</h3>
      <div className="admin-field">
        <label htmlFor="ldap-user-base-dn">User base DN</label>
        <input
          id="ldap-user-base-dn"
          spellCheck={false}
          placeholder="ou=people,dc=example,dc=org"
          maxLength={1024}
          value={userBaseDn}
          onChange={(e) => setUserBaseDn(e.target.value)}
        />
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-user-filter">User filter</label>
        <input
          id="ldap-user-filter"
          spellCheck={false}
          maxLength={1024}
          value={userFilter}
          onChange={(e) => setUserFilter(e.target.value)}
        />
        <p className="g2-muted admin-hint">An LDAP filter in parentheses. Only entries that match it can sign in.</p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-username-attr">Username attribute</label>
        <input
          id="ldap-username-attr"
          spellCheck={false}
          value={usernameAttr}
          onChange={(e) => setUsernameAttr(e.target.value)}
        />
        <p className="g2-muted admin-hint">
          What people type as their username: <code>uid</code>, or <code>sAMAccountName</code> on Active Directory.
        </p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-email-attr">Email attribute</label>
        <input id="ldap-email-attr" spellCheck={false} value={emailAttr} onChange={(e) => setEmailAttr(e.target.value)} />
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-id-attr">ID attribute</label>
        <input id="ldap-id-attr" spellCheck={false} value={idAttr} onChange={(e) => setIdAttr(e.target.value)} />
        <p className="g2-muted admin-hint">
          A value that never changes for an entry, which links it to its git2 account: <code>entryUUID</code>, or{" "}
          <code>objectGUID</code> on Active Directory. It cannot change while accounts are linked; to change it, delete
          the settings and set LDAP up again.
        </p>
      </div>

      <h3>Groups</h3>
      <div className="admin-field">
        <label htmlFor="ldap-group-base-dn">Group base DN</label>
        <input
          id="ldap-group-base-dn"
          spellCheck={false}
          placeholder="ou=groups,dc=example,dc=org"
          maxLength={1024}
          value={groupBaseDn}
          onChange={(e) => setGroupBaseDn(e.target.value)}
        />
        <p className="g2-muted admin-hint">Leave empty to not read groups; then no team is synced.</p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-group-filter">Group filter</label>
        <input
          id="ldap-group-filter"
          spellCheck={false}
          maxLength={1024}
          value={groupFilter}
          onChange={(e) => setGroupFilter(e.target.value)}
        />
        <p className="g2-muted admin-hint">
          Nested groups are not followed. For <code>groupOfUniqueNames</code>, add it here and set the member attribute
          to <code>uniqueMember</code>.
        </p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-member-attr">Member attribute</label>
        <input
          id="ldap-member-attr"
          spellCheck={false}
          value={memberAttr}
          onChange={(e) => setMemberAttr(e.target.value)}
        />
        <p className="g2-muted admin-hint">The group attribute that holds the members&rsquo; DNs.</p>
      </div>

      <label className="admin-check">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> LDAP sign-in is on
      </label>
      <p className="g2-muted admin-hint">
        Off, directory sign-ins are refused and nothing is checked when saving, so LDAP can be turned off while the
        directory is down. Accounts and their sessions stay.
      </p>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={saving || !complete}>
          {saving ? (enabled ? "Checking the directory…" : "Saving…") : enabled ? "Check and save" : "Save"}
        </button>
      </div>
    </form>
  );
}

// DeleteSettings asks first, and says what stays.
function DeleteSettings({ onDeleted }: { onDeleted: () => void }) {
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function remove() {
    setDeleting(true);
    setError(null);
    try {
      await deleteLdapSettings();
      onDeleted();
    } catch (err) {
      // A 404: someone else deleted them already.
      if (err instanceof ApiError && err.status === 404) {
        onDeleted();
        return;
      }
      setError(ldapErrorText(err));
      setDeleting(false);
    }
  }

  return (
    <section className="admin-card admin-form admin-danger-zone">
      <h2>Delete LDAP settings</h2>
      <p>
        LDAP sign-in stops, and git2 forgets which account belongs to which directory entry. Accounts, group mappings and
        team memberships stay, and nothing is revoked: sessions and tokens of directory accounts keep working. To cut
        someone off, disable their account. To pause LDAP, turn it off above instead.
      </p>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-form-actions">
        {confirming ? (
          <>
            <button type="button" className="g2-button admin-danger" disabled={deleting} onClick={() => void remove()}>
              {deleting ? "Deleting…" : "Delete the settings"}
            </button>
            <button type="button" className="g2-button" disabled={deleting} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </>
        ) : (
          <button type="button" className="g2-button admin-danger" onClick={() => setConfirming(true)}>
            Delete settings…
          </button>
        )}
      </div>
    </section>
  );
}

// GroupMappings lists which directory groups put their members in which
// teams (FR-24), and adds and removes mappings. Mappings outlive the
// settings, so they show even when LDAP is not configured.
function GroupMappings({ settings }: { settings: LdapSettings | null }) {
  const [mappings, setMappings] = useState<LdapGroupMapping[] | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    listLdapGroupMappings(ctrl.signal).then(setMappings, (err: unknown) => {
      if (!ctrl.signal.aborted) setLoadError(err);
    });
    return () => ctrl.abort();
  }, [reload]);

  async function remove(m: LdapGroupMapping) {
    setBusy(m.id);
    setError(null);
    try {
      await deleteLdapGroupMapping(m.id);
    } catch (err) {
      // A 404: someone else removed it already; the list is read again anyway.
      if (!(err instanceof ApiError && err.status === 404)) setError(ldapErrorText(err));
    }
    setBusy(null);
    setConfirming(null);
    setReload((n) => n + 1);
  }

  return (
    <section className="admin-card">
      <h2>Group mappings</h2>
      <p className="g2-muted">
        At each LDAP sign-in, a member of a mapped group is put in its team with the role shown; when several of their
        groups map to one team, maintainer wins. Someone no longer in any mapped group of a team leaves it at their next
        sign-in. Memberships an admin made or changed are never touched.
      </p>
      {settings && !settings.group_base_dn && (
        <p className="g2-notice">Groups are not read: set the group base DN above, or no team is synced.</p>
      )}
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      {loadError !== null && <ErrorView error={loadError} />}
      {!mappings && loadError === null && <Loading />}
      {mappings && mappings.length === 0 && <p className="g2-muted">No groups are mapped yet.</p>}
      {mappings && mappings.length > 0 && (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Group</th>
              <th scope="col">Team</th>
              <th scope="col">Role</th>
              <th scope="col">
                <span className="admin-sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {mappings.map((m) => (
              <tr key={m.id}>
                <td className="admin-break">
                  <code>{m.group_dn}</code>
                </td>
                <td>
                  <Link to={`/teams/${m.team_id}`}>{m.team_name}</Link>
                </td>
                <td>{m.role === "maintainer" ? "Maintainer" : "Member"}</td>
                <td>
                  {confirming === m.id ? (
                    <>
                      <button
                        type="button"
                        className="g2-button admin-danger"
                        disabled={busy !== null}
                        onClick={() => void remove(m)}
                      >
                        {busy === m.id ? "Removing…" : "Remove mapping"}
                      </button>{" "}
                      <button
                        type="button"
                        className="g2-button"
                        disabled={busy !== null}
                        onClick={() => setConfirming(null)}
                      >
                        Cancel
                      </button>
                      <p className="g2-muted admin-hint">
                        The memberships it made go at each member&rsquo;s next LDAP sign-in.
                      </p>
                    </>
                  ) : (
                    <button
                      type="button"
                      className="g2-button"
                      disabled={busy !== null}
                      onClick={() => setConfirming(m.id)}
                      aria-label={`Remove the mapping of ${m.group_dn} to ${m.team_name}`}
                    >
                      Remove…
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <AddMapping onAdded={() => setReload((n) => n + 1)} />
    </section>
  );
}

// AddMapping finds the team by its exact name and maps the group to it.
function AddMapping({ onAdded }: { onAdded: () => void }) {
  const [groupDn, setGroupDn] = useState("");
  const [teamName, setTeamName] = useState("");
  const [role, setRole] = useState<TeamRole>("member");
  const [error, setError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const complete = groupDn.trim() !== "" && teamName.trim() !== "";

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!complete) return;
    const wanted = teamName.trim().toLowerCase();
    setAdding(true);
    setError(null);
    try {
      // admin-api's search is a prefix of the name: the exact name is among
      // the first results.
      const page = await listTeams({ query: wanted, pageSize: 20 });
      const team = page.teams.find((t) => t.name === wanted);
      if (!team) {
        setError(`No team is called ${wanted}.`);
        return;
      }
      await createLdapGroupMapping({ group_dn: groupDn.trim(), team_id: team.id, role });
      setGroupDn("");
      setTeamName("");
      setRole("member");
      onAdded();
    } catch (err) {
      setError(ldapErrorText(err));
    } finally {
      setAdding(false);
    }
  }

  return (
    <form className="admin-form" onSubmit={onSubmit} noValidate aria-label="Map a group to a team">
      <h3>Map a group</h3>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-field">
        <label htmlFor="ldap-map-group">Group DN</label>
        <input
          id="ldap-map-group"
          spellCheck={false}
          placeholder="cn=developers,ou=groups,dc=example,dc=org"
          maxLength={1024}
          value={groupDn}
          onChange={(e) => setGroupDn(e.target.value)}
        />
        <p className="g2-muted admin-hint">Case and spaces between the parts do not matter.</p>
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-map-team">Team</label>
        <input
          id="ldap-map-team"
          spellCheck={false}
          autoComplete="off"
          placeholder="Team name"
          value={teamName}
          onChange={(e) => setTeamName(e.target.value)}
        />
      </div>
      <div className="admin-field">
        <label htmlFor="ldap-map-role">Team role</label>
        <select id="ldap-map-role" value={role} onChange={(e) => setRole(e.target.value as TeamRole)}>
          <option value="member">Member</option>
          <option value="maintainer">Maintainer</option>
        </select>
      </div>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button" disabled={adding || !complete}>
          {adding ? "Adding…" : "Add mapping"}
        </button>
      </div>
    </form>
  );
}
