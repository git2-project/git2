import {
  ApiError,
  deleteTeam,
  getTeam,
  listTeamMembers,
  listUsers,
  putTeamMember,
  removeTeamMember,
  updateTeam,
  type Team,
  type TeamMember,
  type TeamRole,
  type UpdateTeamRequest,
} from "@git2/api";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { errorText } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";
import { maxDescription } from "./NewTeamPage";

const notFound = "This team does not exist.";

const ldapHint =
  "Kept in step with the directory by the LDAP sync. Removed, it comes back at the user's next LDAP sign-in while their group maps to this team. Changing the role here makes it yours.";

// TeamPage shows one team (WBS-3.1, FR-15): rename it, change its
// description, add and remove members and set their team role, or delete it.
export function TeamPage() {
  const { id = "" } = useParams();
  const created = (useLocation().state as { created?: boolean } | null)?.created === true;
  const [team, setTeam] = useState<Team | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [reload, setReload] = useState(0);
  const refresh = useCallback(() => setReload((n) => n + 1), []);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    getTeam(id, ctrl.signal).then(setTeam, (err: unknown) => {
      if (!ctrl.signal.aborted) setLoadError(err);
    });
    return () => ctrl.abort();
  }, [id, reload]);

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/teams">Teams</Link>
        </p>
        {team && team.id === id ? (
          <>
            <h1>{team.name}</h1>
            <p className="g2-muted">
              {team.member_count === 1 ? "1 member" : `${team.member_count} members`} · created{" "}
              <span title={fullDate(team.created_at)}>{timeAgo(team.created_at)}</span> ·{" "}
              <Link to={`/audit-log?object_type=team&object_id=${encodeURIComponent(team.id)}`}>Changes to this team</Link>
            </p>
          </>
        ) : (
          <h1>Team</h1>
        )}
      </header>

      {created && team && (
        <p className="g2-notice" role="status">
          Team created. Add its members below.
        </p>
      )}
      {loadError !== null && <ErrorView error={loadError} notFound={notFound} />}
      {!team && loadError === null && <Loading />}
      {team && team.id === id && (
        <>
          {/* The key resets the form when the saved team changes under it. */}
          <TeamForm key={`${team.name}|${team.description}`} team={team} onSaved={setTeam} onFault={refresh} />
          <Members team={team} onChanged={refresh} />
          <DeleteTeam team={team} />
        </>
      )}
    </section>
  );
}

function TeamForm({ team, onSaved, onFault }: { team: Team; onSaved: (t: Team) => void; onFault: () => void }) {
  const [name, setName] = useState(team.name);
  const [description, setDescription] = useState(team.description);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const change: UpdateTeamRequest = {};
  if (name.trim() !== team.name) change.name = name.trim();
  if (description.trim() !== team.description) change.description = description.trim();
  const dirty = Object.keys(change).length > 0;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!dirty) return;
    setSaving(true);
    setError(null);
    try {
      onSaved(await updateTeam(team.id, change));
    } catch (err) {
      setError(errorText(err, notFound));
      setSaving(false);
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) onFault();
    }
  }

  return (
    <form className="admin-card admin-form" onSubmit={onSubmit} noValidate>
      <h2>Team</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-field">
        <label htmlFor="team-name">Name</label>
        <input
          id="team-name"
          autoComplete="off"
          spellCheck={false}
          maxLength={39}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </div>
      <div className="admin-field">
        <label htmlFor="team-description">Description</label>
        <textarea
          id="team-description"
          rows={3}
          maxLength={maxDescription}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!dirty || saving}>
          {saving ? "Saving…" : "Save changes"}
        </button>
      </div>
    </form>
  );
}

// Members lists the team's members by username, a page at a time, and adds,
// changes and removes them. Every change reads the first page again, so the
// list and the count stay true.
function Members({ team, onChanged }: { team: Team; onChanged: () => void }) {
  const [members, setMembers] = useState<TeamMember[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<unknown>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<string | null>(null); // a user id, or "add"
  const [confirming, setConfirming] = useState<string | null>(null);
  const inFlight = useRef<AbortController | null>(null);

  const load = useCallback(
    (pageToken?: string) => {
      inFlight.current?.abort();
      const ctrl = new AbortController();
      inFlight.current = ctrl;
      setLoading(true);
      setError(null);
      listTeamMembers(team.id, { pageToken, signal: ctrl.signal }).then(
        (page) => {
          if (ctrl.signal.aborted) return;
          setMembers((prev) => (pageToken ? [...prev, ...page.members] : page.members));
          setNext(page.next_page_token);
          setLoading(false);
        },
        (err: unknown) => {
          if (ctrl.signal.aborted) return;
          setError(err);
          setLoading(false);
        },
      );
    },
    [team.id],
  );

  useEffect(() => {
    load();
    return () => inFlight.current?.abort();
  }, [load]);

  async function run(key: string, action: () => Promise<unknown>) {
    setBusy(key);
    setActionError(null);
    try {
      await action();
      setConfirming(null);
      load();
      onChanged();
    } catch (err) {
      setActionError(errorText(err, "That user or team no longer exists."));
      // A fault may have done it anyway: read the list again.
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) load();
    } finally {
      setBusy(null);
    }
  }

  return (
    <section className="admin-card">
      <h2>Members</h2>
      {actionError && (
        <p className="g2-error" role="alert">
          {actionError}
        </p>
      )}
      <AddMember team={team} busy={busy === "add"} onAdd={(userId, role) => run("add", () => putTeamMember(team.id, userId, role))} />

      {members.length > 0 && (
        <table className="admin-table admin-members">
          <thead>
            <tr>
              <th scope="col">User</th>
              <th scope="col">Team role</th>
              <th scope="col">
                <span className="admin-sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {members.map((m) => (
              <tr key={m.user.id}>
                <td>
                  <Link to={`/users/${m.user.id}`}>{m.user.username}</Link>{" "}
                  {m.from_ldap && (
                    <span className="admin-badge" title={ldapHint}>
                      LDAP
                    </span>
                  )}
                </td>
                <td>
                  <label>
                    <span className="admin-sr-only">Team role of {m.user.username}</span>
                    <select
                      value={m.role}
                      disabled={busy !== null}
                      onChange={(e) => {
                        const role = e.target.value as TeamRole;
                        void run(m.user.id, () => putTeamMember(team.id, m.user.id, role));
                      }}
                    >
                      <option value="member">Member</option>
                      <option value="maintainer">Maintainer</option>
                    </select>
                  </label>
                </td>
                <td className="admin-nowrap">
                  {confirming === m.user.id ? (
                    <>
                      <button
                        type="button"
                        className="g2-button admin-danger"
                        disabled={busy !== null}
                        onClick={() => void run(m.user.id, () => removeTeamMember(team.id, m.user.id))}
                      >
                        {busy === m.user.id ? "Removing…" : `Remove ${m.user.username}`}
                      </button>{" "}
                      <button type="button" className="g2-button" disabled={busy !== null} onClick={() => setConfirming(null)}>
                        Cancel
                      </button>
                      {m.from_ldap && <p className="g2-muted admin-hint">The LDAP sync adds them back at their next sign-in.</p>}
                    </>
                  ) : (
                    <button type="button" className="g2-button" disabled={busy !== null} onClick={() => setConfirming(m.user.id)}>
                      Remove…
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {!loading && !error && members.length === 0 && <p className="g2-muted">No members yet.</p>}
      {error !== null && <ErrorView error={error} notFound={notFound} />}
      {loading && <Loading />}
      {!loading && next && (
        <div>
          <button type="button" className="g2-button" onClick={() => load(next)}>
            Load more
          </button>
        </div>
      )}
      <p className="g2-muted admin-hint">
        A maintainer may also manage the team: rename it and add or remove members (from Dash, once it has team pages).
        The team role does not change what the team may do with a repository; that is set on the repository.
      </p>
    </section>
  );
}

// AddMember finds a user by their exact username and adds them.
function AddMember({ team, busy, onAdd }: { team: Team; busy: boolean; onAdd: (userId: string, role: TeamRole) => void }) {
  const [username, setUsername] = useState("");
  const [role, setRole] = useState<TeamRole>("member");
  const [error, setError] = useState<string | null>(null);
  const [finding, setFinding] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const wanted = username.trim().toLowerCase();
    if (!wanted) return;
    setFinding(true);
    setError(null);
    try {
      // admin-api's search is a prefix of the username or email: the exact
      // username is among the first results.
      const page = await listUsers({ query: wanted, pageSize: 20 });
      const user = page.users.find((u) => u.username === wanted);
      if (!user) {
        setError(`No user is called ${wanted}.`);
        return;
      }
      onAdd(user.id, role);
      setUsername("");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setFinding(false);
    }
  }

  return (
    <form className="admin-add-member" onSubmit={onSubmit} noValidate aria-label={`Add a member to ${team.name}`}>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-filters">
        <label className="admin-search">
          <span className="admin-sr-only">Username to add</span>
          <input
            placeholder="Username to add"
            autoComplete="off"
            spellCheck={false}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label>
          <span className="admin-sr-only">Team role for the new member</span>
          <select value={role} onChange={(e) => setRole(e.target.value as TeamRole)}>
            <option value="member">Member</option>
            <option value="maintainer">Maintainer</option>
          </select>
        </label>
        <button type="submit" className="g2-button" disabled={busy || finding || username.trim() === ""}>
          {busy || finding ? "Adding…" : "Add"}
        </button>
      </div>
    </form>
  );
}

// DeleteTeam asks first, and says what goes with the team.
function DeleteTeam({ team }: { team: Team }) {
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function remove() {
    setDeleting(true);
    setError(null);
    try {
      await deleteTeam(team.id);
      navigate("/teams", { replace: true });
    } catch (err) {
      setError(errorText(err, notFound));
      setDeleting(false);
    }
  }

  return (
    <section className="admin-card admin-form admin-danger-zone">
      <h2>Delete team</h2>
      <p>
        The team and its memberships go; its users stay. Repositories shared with the team are no longer shared with
        them, and LDAP group mappings to it are removed.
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
              {deleting ? "Deleting…" : `Delete ${team.name}`}
            </button>
            <button type="button" className="g2-button" disabled={deleting} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </>
        ) : (
          <button type="button" className="g2-button admin-danger" onClick={() => setConfirming(true)}>
            Delete team…
          </button>
        )}
      </div>
    </section>
  );
}
