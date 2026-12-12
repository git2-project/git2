import { ApiError, getHealth, type ServiceHealth } from "@git2/api";
import { useCallback, useEffect, useRef, useState } from "react";
import { Loading } from "../components/Status";
import { errorText } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";

// How often the page reads the health again, while it is visible.
export const pollMs = 15_000;
// Each service checks every 10 s; a result older than this means its
// checker is stuck.
const staleMs = 60_000;

const about: Record<string, string> = {
  git2: "Sign-in, Admin and the Dash API",
  "git-svc": "Repositories, and Git over HTTPS",
  "ci-svc": "Pipelines and runners",
};

const statusLabel: Record<ServiceHealth["status"], string> = {
  ok: "Healthy",
  unhealthy: "Unhealthy",
  down: "Down",
  not_configured: "Not configured",
};

// healthErrorText: the route checks the caller's role in Postgres, so a 5xx
// here most likely means git2's own database is down.
function healthErrorText(err: unknown): string {
  if (err instanceof ApiError && err.status >= 500) {
    return "git2 could not read the health of its services, most likely because its database is down. git2's /healthz shows Postgres and Redis without sign-in.";
  }
  return errorText(err);
}

// HealthPage is Admin → Health (WBS-11.2, FR-69, UC-24): git2 and the
// services next to it, with the dependencies each one checks (FR-07).
export function HealthPage() {
  const [services, setServices] = useState<ServiceHealth[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [readAt, setReadAt] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const ctrlRef = useRef<AbortController | null>(null);

  const load = useCallback(async () => {
    ctrlRef.current?.abort();
    const ctrl = new AbortController();
    ctrlRef.current = ctrl;
    setLoading(true);
    try {
      const s = await getHealth(ctrl.signal);
      setServices(s);
      setError(null);
      setReadAt(Date.now());
    } catch (err) {
      // The last result stays on screen, with the error above it.
      if (!ctrl.signal.aborted) setError(err);
    } finally {
      if (!ctrl.signal.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    const timer = setInterval(() => {
      if (document.visibilityState !== "hidden") void load();
    }, pollMs);
    const onVisible = () => {
      if (document.visibilityState === "visible") void load();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
      ctrlRef.current?.abort();
    };
  }, [load]);

  const failing = services?.filter((s) => s.status === "unhealthy" || s.status === "down") ?? [];

  return (
    <section className="admin-page">
      <header className="admin-page-header">
        <h1>Health</h1>
        <p className="g2-muted">
          Each service checks what it depends on every 10 seconds. This page reads them again every{" "}
          {pollMs / 1000} seconds.
        </p>
      </header>

      {error !== null && (
        <p className="g2-error" role="alert">
          {healthErrorText(error)}
        </p>
      )}
      {!services && error === null && <Loading />}
      {services && (
        <section className="admin-card">
          <div className="admin-card-header">
            <h2>{failing.length === 0 ? "Every service is healthy" : `${failing.length} of ${services.length} need attention`}</h2>
            <button type="button" className="g2-button" disabled={loading} onClick={() => void load()}>
              {loading ? "Reading…" : "Refresh"}
            </button>
          </div>
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">Status</th>
                <th scope="col">Dependencies</th>
                <th scope="col">Checked</th>
              </tr>
            </thead>
            <tbody>
              {services.map((s) => (
                <ServiceRow key={s.name} service={s} now={readAt ?? Date.now()} />
              ))}
            </tbody>
          </table>
        </section>
      )}
    </section>
  );
}

function ServiceRow({ service: s, now }: { service: ServiceHealth; now: number }) {
  const checks = Object.entries(s.checks).sort(([a], [b]) => a.localeCompare(b));
  // For a down service checked_at is git2's own attempt, so never stale.
  const stale = s.checked_at !== null && now - new Date(s.checked_at).getTime() > staleMs;
  return (
    <tr>
      <th scope="row">
        {s.name}
        {about[s.name] && <p className="g2-muted admin-hint">{about[s.name]}</p>}
      </th>
      <td>
        <span className={s.status === "ok" ? "admin-status" : s.status === "not_configured" ? "" : "admin-status admin-status-off"}>
          {statusLabel[s.status]}
        </span>
        {s.status === "down" && <p className="g2-muted admin-hint">Its health check did not answer.</p>}
        {s.status === "not_configured" && s.name === "ci-svc" && (
          <p className="g2-muted admin-hint">
            Set CI_SVC_HEALTH_URL (ci-svc&rsquo;s metrics port, such as http://ci-svc:9092/healthz) and restart git2.
          </p>
        )}
      </td>
      <td>
        {checks.length === 0 ? (
          <span className="g2-muted">—</span>
        ) : (
          <ul className="admin-checks">
            {checks.map(([name, v]) => (
              <li key={name} className={v === "up" ? "admin-status" : "admin-status admin-status-off"}>
                {name} {v}
              </li>
            ))}
          </ul>
        )}
      </td>
      <td>
        {s.checked_at ? (
          <span title={fullDate(s.checked_at)}>{timeAgo(s.checked_at, now)}</span>
        ) : (
          <span className="g2-muted">—</span>
        )}
        {stale && <p className="g2-error admin-hint">Over a minute old: its checks may be stuck.</p>}
      </td>
    </tr>
  );
}
