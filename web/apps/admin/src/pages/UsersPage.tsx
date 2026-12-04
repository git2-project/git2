import { listUsers, type AdminUser, type InstanceRole } from "@git2/api";
import { useAuth } from "@git2/ui";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { fullDate, timeAgo } from "../lib/format";

type StatusFilter = "" | "active" | "disabled";

// How long typing pauses before the list is searched.
const searchDelay = 250;

// UsersPage lists every account, oldest first, a page at a time (WBS-3.1).
// The search is a prefix of the username or email, as admin-api does it.
export function UsersPage() {
  const { user: me } = useAuth();
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [role, setRole] = useState<"" | InstanceRole>("");
  const [status, setStatus] = useState<StatusFilter>("");

  const [users, setUsers] = useState<AdminUser[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  // One request at a time: changing a filter aborts the page in flight, so
  // an old answer never lands in the new list.
  const inFlight = useRef<AbortController | null>(null);

  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim()), searchDelay);
    return () => clearTimeout(t);
  }, [search]);

  const load = (pageToken?: string) => {
    inFlight.current?.abort();
    const ctrl = new AbortController();
    inFlight.current = ctrl;
    setLoading(true);
    setError(null);
    listUsers({
      query,
      role: role || undefined,
      active: status === "" ? undefined : status === "active",
      pageToken,
      signal: ctrl.signal,
    }).then(
      (page) => {
        if (ctrl.signal.aborted) return;
        setUsers((prev) => (pageToken ? [...prev, ...page.users] : page.users));
        setNext(page.next_page_token);
        setLoading(false);
      },
      (err: unknown) => {
        if (ctrl.signal.aborted) return;
        setError(err);
        setLoading(false);
      },
    );
  };

  useEffect(() => {
    setUsers([]);
    setNext(undefined);
    load();
    return () => inFlight.current?.abort();
    // load reads the filters listed here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, role, status]);

  const filtered = query !== "" || role !== "" || status !== "";

  return (
    <section className="admin-page">
      <header className="admin-page-header admin-page-header-row">
        <div>
          <h1>Users</h1>
          <p className="g2-muted">Accounts on this instance. Disabled accounts keep their history.</p>
        </div>
        <Link to="/users/new" className="g2-button g2-primary">
          New user
        </Link>
      </header>

      <div className="admin-filters" role="search">
        <label className="admin-search">
          <span className="admin-sr-only">Search users</span>
          <input
            type="search"
            placeholder="Search by username or email"
            autoComplete="off"
            spellCheck={false}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </label>
        <label>
          <span className="admin-sr-only">Role</span>
          <select value={role} onChange={(e) => setRole(e.target.value as "" | InstanceRole)}>
            <option value="">All roles</option>
            <option value="admin">Admins</option>
            <option value="user">Users</option>
          </select>
        </label>
        <label>
          <span className="admin-sr-only">Status</span>
          <select value={status} onChange={(e) => setStatus(e.target.value as StatusFilter)}>
            <option value="">Any status</option>
            <option value="active">Active</option>
            <option value="disabled">Disabled</option>
          </select>
        </label>
      </div>

      {users.length > 0 && (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Username</th>
              <th scope="col">Email</th>
              <th scope="col">Role</th>
              <th scope="col">Status</th>
              <th scope="col">Created</th>
            </tr>
          </thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id}>
                <td>
                  <Link to={`/users/${u.id}`} className="admin-strong-link">
                    {u.username}
                  </Link>
                  {u.id === me?.id && <span className="admin-badge">you</span>}
                </td>
                <td className="admin-break">{u.email}</td>
                <td>
                  <RoleBadge role={u.role} />
                </td>
                <td>
                  <StatusBadge active={u.is_active} />
                </td>
                <td className="g2-muted admin-nowrap" title={fullDate(u.created_at)}>
                  {timeAgo(u.created_at)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {!loading && !error && users.length === 0 && (
        <div className="admin-empty">
          <p>{filtered ? "No users match these filters." : "There are no users yet."}</p>
        </div>
      )}

      {error !== null && <ErrorView error={error} />}
      {loading && <Loading />}
      {!loading && next && (
        <div>
          <button type="button" className="g2-button" onClick={() => load(next)}>
            Load more
          </button>
        </div>
      )}
    </section>
  );
}

export function RoleBadge({ role }: { role: InstanceRole }) {
  return <span className={role === "admin" ? "admin-badge admin-badge-accent" : "admin-badge"}>{role}</span>;
}

export function StatusBadge({ active }: { active: boolean }) {
  return active ? (
    <span className="admin-status">Active</span>
  ) : (
    <span className="admin-status admin-status-off">Disabled</span>
  );
}
