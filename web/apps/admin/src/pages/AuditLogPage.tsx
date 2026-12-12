import { listAuditLog, type AuditEntry } from "@git2/api";
import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { fullDate, timeAgo } from "../lib/format";

// How long typing pauses before the log is searched.
const searchDelay = 250;

// The action filter: every action of one kind ("user." is a prefix to
// admin-api), or all.
export const actionGroups: { value: string; label: string }[] = [
  { value: "", label: "All actions" },
  { value: "user.", label: "Users" },
  { value: "team.", label: "Teams" },
  { value: "oidc_provider.", label: "OIDC providers" },
  { value: "ldap.", label: "LDAP" },
  { value: "settings.", label: "Settings" },
  { value: "setup.", label: "Setup" },
];

const actionLabels: Record<string, string> = {
  "setup.first_admin": "Created the first admin",
  "user.create": "Created user",
  "user.update": "Changed user",
  "user.disable": "Disabled user",
  "user.enable": "Enabled user",
  "team.create": "Created team",
  "team.update": "Changed team",
  "team.delete": "Deleted team",
  "team.member_put": "Set team member",
  "team.member_remove": "Removed team member",
  "oidc_provider.create": "Added sign-in provider",
  "oidc_provider.update": "Changed sign-in provider",
  "oidc_provider.delete": "Deleted sign-in provider",
  "ldap.settings_create": "Set up LDAP",
  "ldap.settings_update": "Changed LDAP settings",
  "ldap.settings_delete": "Removed LDAP",
  "ldap.mapping_create": "Mapped an LDAP group",
  "ldap.mapping_delete": "Removed an LDAP group mapping",
  "settings.instance_update": "Changed instance settings",
};

// actionLabel reads an action for people; one this page does not know yet
// (a newer server) shows as it is.
export function actionLabel(action: string): string {
  return actionLabels[action] ?? action;
}

// AuditLogPage is Admin's view of the audit log (WBS-11.2, FR-68): every
// admin action, newest first, searchable by actor, kind of action and date.
// The filters live in the address, so a search can be linked to, as the
// user page does for "changes to this account". The log is read only.
export function AuditLogPage() {
  const [params, setParams] = useSearchParams();
  // The latest params. A filter set late (the actor box, 250 ms after the
  // last key) must build on them, not on the render that started its timer:
  // react-router's functional update reads that render's params too, so
  // without this a filter picked meanwhile is undone (#101 review).
  const latestParams = useRef(params);
  latestParams.current = params;
  const actor = params.get("actor") ?? "";
  const action = params.get("action") ?? "";
  const objectType = params.get("object_type") ?? "";
  const objectId = params.get("object_id") ?? "";
  const fromDay = params.get("from") ?? "";
  const toDay = params.get("to") ?? "";

  // The actor box searches once typing pauses. Usernames are lowercase, and
  // the search is exact (admin-api), so the box says so and lowercases.
  const [actorInput, setActorInput] = useState(actor);
  useEffect(() => setActorInput(actor), [actor]);
  useEffect(() => {
    const t = setTimeout(() => {
      const wanted = actorInput.trim().toLowerCase();
      if (wanted !== actor) setParam("actor", wanted);
    }, searchDelay);
    return () => clearTimeout(t);
    // setParam updates from the latest params itself.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [actorInput]);

  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  // One request at a time: a new filter aborts the page in flight.
  const inFlight = useRef<AbortController | null>(null);

  function setParam(name: string, value: string) {
    const next = new URLSearchParams(latestParams.current);
    if (value) next.set(name, value);
    else next.delete(name);
    setParams(next, { replace: true });
  }

  const load = (pageToken?: string) => {
    inFlight.current?.abort();
    const ctrl = new AbortController();
    inFlight.current = ctrl;
    setLoading(true);
    setError(null);
    listAuditLog({
      actor: actor || undefined,
      action: action || undefined,
      objectType: objectType || undefined,
      objectId: objectId || undefined,
      from: dayStart(fromDay),
      to: dayStart(toDay, 1),
      pageToken,
      signal: ctrl.signal,
    }).then(
      (page) => {
        if (ctrl.signal.aborted) return;
        setEntries((prev) => (pageToken ? [...prev, ...page.entries] : page.entries));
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
    setEntries([]);
    setNext(undefined);
    load();
    return () => inFlight.current?.abort();
    // load reads the filters listed here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [actor, action, objectType, objectId, fromDay, toDay]);

  const filtered = actor !== "" || action !== "" || objectId !== "" || fromDay !== "" || toDay !== "";
  // The object a link narrowed the log to, named by its newest entry.
  const objectName = objectId ? entries.find((e) => e.object_id === objectId)?.object_name : undefined;

  return (
    <section className="admin-page">
      <header className="admin-page-header">
        <h1>Audit log</h1>
        <p className="g2-muted">
          Every admin action, newest first. Entries cannot be changed or deleted. Secrets are never recorded.
        </p>
      </header>

      {objectId && (
        <p className="g2-notice" role="status">
          Only actions on {objectType || "the object"} <strong>{objectName ?? objectId}</strong>
          {objectType === "user" && <> (team memberships are actions on the team, so they are not listed here)</>}.{" "}
          <button
            type="button"
            className="admin-link-button"
            onClick={() => {
              const next = new URLSearchParams(latestParams.current);
              next.delete("object_type");
              next.delete("object_id");
              setParams(next, { replace: true });
            }}
          >
            Show all
          </button>
        </p>
      )}

      <div className="admin-filters" role="search">
        <label className="admin-search">
          <span className="admin-sr-only">Actor</span>
          <input
            type="search"
            placeholder="Exact username of the actor"
            autoComplete="off"
            spellCheck={false}
            value={actorInput}
            onChange={(e) => setActorInput(e.target.value)}
          />
        </label>
        <label>
          <span className="admin-sr-only">Action</span>
          <select value={action} onChange={(e) => setParam("action", e.target.value)}>
            {actionGroups.map((g) => (
              <option key={g.value} value={g.value}>
                {g.label}
              </option>
            ))}
          </select>
        </label>
        <label className="admin-date">
          <span>From</span>
          <input type="date" value={fromDay} max={toDay || undefined} onChange={(e) => setParam("from", e.target.value)} />
        </label>
        <label className="admin-date">
          <span>To</span>
          <input type="date" value={toDay} min={fromDay || undefined} onChange={(e) => setParam("to", e.target.value)} />
        </label>
      </div>

      {entries.length > 0 && (
        <table className="admin-table admin-audit">
          <thead>
            <tr>
              <th scope="col">When</th>
              <th scope="col">Actor</th>
              <th scope="col">Action</th>
              <th scope="col">On</th>
              <th scope="col">Details</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((e) => (
              <tr key={e.id}>
                <td className="g2-muted admin-nowrap" title={fullDate(e.at)}>
                  {timeAgo(e.at)}
                </td>
                <td>
                  {e.actor_id ? (
                    <Link to={`/users/${e.actor_id}`}>{e.actor_username}</Link>
                  ) : (
                    <span className="g2-muted">{e.actor_username || "system"}</span>
                  )}
                </td>
                <td>
                  <span title={e.action}>{actionLabel(e.action)}</span>
                </td>
                <td className="admin-break">
                  <ObjectRef entry={e} />
                </td>
                <td className="admin-break">
                  <DetailList entry={e} />
                  {(e.client_ip || e.request_id) && (
                    <p className="g2-muted admin-audit-origin">
                      {e.client_ip && <>from {e.client_ip}</>}
                      {e.client_ip && e.request_id && " · "}
                      {e.request_id && <>request {e.request_id}</>}
                    </p>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {!loading && !error && entries.length === 0 && (
        <div className="admin-empty">
          <p>{filtered ? "No entries match these filters." : "Nothing has been recorded yet."}</p>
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

// ObjectRef names what an action was on, with a link where Admin has a page
// for it.
function ObjectRef({ entry: e }: { entry: AuditEntry }) {
  const name = e.object_name || e.object_id;
  if (e.object_type === "user" && e.object_id) return <Link to={`/users/${e.object_id}`}>{name}</Link>;
  return (
    <>
      {name} <span className="g2-muted">({objectTypeLabel(e.object_type)})</span>
    </>
  );
}

function objectTypeLabel(t: string): string {
  switch (t) {
    case "team":
      return "team";
    case "oidc_provider":
      return "sign-in provider";
    case "ldap_settings":
      return "LDAP";
    case "ldap_mapping":
      return "LDAP group mapping";
    case "user":
      return "user";
    case "settings":
      return "settings";
    default:
      return t;
  }
}

// DetailList shows what changed: "role: user → admin", "client secret
// changed". Team membership reads as a sentence.
function DetailList({ entry: e }: { entry: AuditEntry }) {
  const lines = detailLines(e);
  if (lines.length === 0) return null;
  return (
    <ul className="admin-plain-list admin-audit-details">
      {lines.map((l) => (
        <li key={l}>{l}</li>
      ))}
    </ul>
  );
}

export function detailLines(e: AuditEntry): string[] {
  const d = e.details as Record<string, unknown>;
  if (e.action === "team.member_put") {
    const who = String(d.username || d.user_id || "someone");
    const role = isChange(d.role) ? d.role.to : d.role;
    const lines = [d.added ? `added ${who} as ${String(role)}` : `${who} is now ${String(role)}`];
    if (isChange(d.role)) lines[0] += ` (was ${String(d.role.from)})`;
    if (d.taken_over_from_ldap) lines.push("taken over from the LDAP sync");
    return lines;
  }
  if (e.action === "team.member_remove") return [`removed ${String(d.username || d.user_id || "someone")}`];
  const out: string[] = [];
  for (const [key, value] of Object.entries(d)) {
    if (key === "user_id") continue;
    const label = key.replace(/_/g, " ");
    if (value === "changed") out.push(`${label} changed`);
    else if (isChange(value)) out.push(`${label}: ${show(value.from)} → ${show(value.to)}`);
    else if (key === "sessions_ended" && value === false) out.push("sessions not ended yet; disable again to finish");
    else out.push(`${label}: ${show(value)}`);
  }
  return out;
}

function isChange(v: unknown): v is { from: unknown; to: unknown } {
  return typeof v === "object" && v !== null && "from" in v && "to" in v;
}

function show(v: unknown): string {
  if (v === "" || v === null || v === undefined) return "(empty)";
  if (typeof v === "boolean") return v ? "yes" : "no";
  return String(v);
}

// dayStart turns a date input's "2026-12-11" into the RFC 3339 time of that
// local midnight, plus days. "" stays unset.
function dayStart(day: string, plusDays = 0): string | undefined {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return undefined;
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d + plusDays).toISOString();
}
