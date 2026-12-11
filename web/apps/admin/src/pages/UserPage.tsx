import { ApiError, getUser, updateUser, type AdminUserDetail, type InstanceRole, type UpdateUserRequest } from "@git2/api";
import { useAuth } from "@git2/ui";
import { useEffect, useState, type FormEvent } from "react";
import { Link, useLocation, useParams } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { errorText } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";
import { RoleBadge, StatusBadge } from "./UsersPage";

const notFound = "This user does not exist.";

// UserPage shows one account and lets an admin change its email and role, and
// disable or enable it (WBS-3.1, FR-08, FR-14). Usernames cannot change in v0.
export function UserPage() {
  const { id = "" } = useParams();
  const created = (useLocation().state as { created?: boolean } | null)?.created === true;
  const [user, setUser] = useState<AdminUserDetail | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    getUser(id, ctrl.signal).then(
      (u) => setUser(u),
      (err: unknown) => {
        if (!ctrl.signal.aborted) setLoadError(err);
      },
    );
    return () => ctrl.abort();
  }, [id, reload]);

  // save sends one change. After a fault, part of it may already be saved
  // (admin-api's contract), so the user is read again rather than trusted.
  async function save(change: UpdateUserRequest): Promise<string | null> {
    try {
      const updated = await updateUser(id, change);
      setUser((prev) => (prev ? { ...prev, ...updated } : prev));
      return null;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) setReload((n) => n + 1);
      return errorText(err, notFound);
    }
  }

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/users">Users</Link>
        </p>
        {user && user.id === id ? (
          <>
            <h1>
              {user.username} <RoleBadge role={user.role} /> <StatusBadge active={user.is_active} />
            </h1>
            <p className="g2-muted">
              Created <span title={fullDate(user.created_at)}>{timeAgo(user.created_at)}</span> · updated{" "}
              <span title={fullDate(user.updated_at)}>{timeAgo(user.updated_at)}</span> ·{" "}
              <Link to={`/audit-log?object_type=user&object_id=${encodeURIComponent(user.id)}`}>Changes to this account</Link>
              {user.role === "admin" && (
                <>
                  {" "}
                  · <Link to={`/audit-log?actor=${encodeURIComponent(user.username)}`}>Actions by {user.username}</Link>
                </>
              )}
            </p>
          </>
        ) : (
          <h1>User</h1>
        )}
      </header>

      {created && user && (
        <p className="g2-notice" role="status">
          Account created. {user.username} can sign in with the password you set.
        </p>
      )}
      {loadError !== null && <ErrorView error={loadError} notFound={notFound} />}
      {!user && loadError === null && <Loading />}
      {user && user.id === id && (
        // The key resets the forms when the saved user changes under them.
        <UserForms key={`${user.email}|${user.role}|${user.is_active}`} user={user} save={save} />
      )}
    </section>
  );
}

function UserForms({ user, save }: { user: AdminUserDetail; save: (c: UpdateUserRequest) => Promise<string | null> }) {
  const { user: me } = useAuth();
  const self = me?.id === user.id;

  return (
    <>
      <AccountForm user={user} self={self} save={save} />

      <section className="admin-card">
        <h2>Teams</h2>
        {user.teams.length === 0 ? (
          <p className="g2-muted">Not in any team.</p>
        ) : (
          <ul className="admin-plain-list">
            {user.teams.map((t) => (
              <li key={t.team.id}>
                <strong>{t.team.name}</strong> <span className="admin-badge">{t.role}</span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <AccessForm user={user} self={self} save={save} />
    </>
  );
}

function AccountForm({
  user,
  self,
  save,
}: {
  user: AdminUserDetail;
  self: boolean;
  save: (c: UpdateUserRequest) => Promise<string | null>;
}) {
  const [email, setEmail] = useState(user.email);
  const [role, setRole] = useState<InstanceRole>(user.role);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const change: UpdateUserRequest = {};
  if (email.trim().toLowerCase() !== user.email) change.email = email.trim();
  if (role !== user.role) change.role = role;
  const dirty = Object.keys(change).length > 0;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!dirty) return;
    setSaving(true);
    setError(null);
    const err = await save(change);
    // On success the parent remounts this form with the saved values.
    if (err) {
      setError(err);
      setSaving(false);
    }
  }

  return (
    <form className="admin-card admin-form" onSubmit={onSubmit} noValidate>
      <h2>Account</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-field">
        <label htmlFor="user-username">Username</label>
        <input id="user-username" value={user.username} readOnly aria-describedby="user-username-hint" />
        <p id="user-username-hint" className="g2-muted admin-hint">
          Usernames are part of repository URLs and cannot be changed.
        </p>
      </div>
      <div className="admin-field">
        <label htmlFor="user-email">Email</label>
        <input
          id="user-email"
          type="email"
          autoComplete="off"
          spellCheck={false}
          maxLength={254}
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
      </div>
      <div className="admin-field">
        <label htmlFor="user-role">Role</label>
        <select
          id="user-role"
          value={role}
          disabled={self}
          aria-describedby={self ? "user-role-hint" : undefined}
          onChange={(e) => setRole(e.target.value as InstanceRole)}
        >
          <option value="user">User</option>
          <option value="admin">Admin</option>
        </select>
        {self && (
          <p id="user-role-hint" className="g2-muted admin-hint">
            You cannot change your own role. Another admin can.
          </p>
        )}
      </div>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!dirty || saving}>
          {saving ? "Saving…" : "Save changes"}
        </button>
      </div>
    </form>
  );
}

// AccessForm disables or enables the account. Disabling ends every session
// and rejects the user's tokens at once (FR-14), so it asks first.
function AccessForm({
  user,
  self,
  save,
}: {
  user: AdminUserDetail;
  self: boolean;
  save: (c: UpdateUserRequest) => Promise<string | null>;
}) {
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function apply(isActive: boolean) {
    setSaving(true);
    setError(null);
    const err = await save({ is_active: isActive });
    if (err) {
      setError(err);
      setSaving(false);
    }
  }

  if (!user.is_active) {
    return (
      <section className="admin-card admin-form">
        <h2>Account disabled</h2>
        <p>
          {user.username} cannot sign in, and their tokens are rejected. Enabling the account lets them sign in again.
          Sessions and personal access tokens from before it was disabled stay invalid.
        </p>
        {error && (
          <p className="g2-error" role="alert">
            {error}
          </p>
        )}
        <div className="admin-form-actions">
          <button type="button" className="g2-button" disabled={saving} onClick={() => void apply(true)}>
            {saving ? "Enabling…" : "Enable account"}
          </button>
        </div>
      </section>
    );
  }

  if (self) {
    return (
      <section className="admin-card admin-form">
        <h2>Disable account</h2>
        <p className="g2-muted">You cannot disable your own account. Another admin can.</p>
      </section>
    );
  }

  return (
    <section className="admin-card admin-form admin-danger-zone">
      <h2>Disable account</h2>
      <p>
        {user.username} is signed out everywhere at once, and their tokens, personal access tokens included, stop
        working. Their repositories and history stay. You can enable the account again later.
      </p>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-form-actions">
        {confirming ? (
          <>
            <button type="button" className="g2-button admin-danger" disabled={saving} onClick={() => void apply(false)}>
              {saving ? "Disabling…" : `Disable ${user.username}`}
            </button>
            <button type="button" className="g2-button" disabled={saving} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </>
        ) : (
          <button type="button" className="g2-button admin-danger" onClick={() => setConfirming(true)}>
            Disable account…
          </button>
        )}
      </div>
    </section>
  );
}
