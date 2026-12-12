import { listTeams, type Team } from "@git2/api";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { fullDate, timeAgo } from "../lib/format";

// How long typing pauses before the list is searched.
const searchDelay = 250;

// TeamsPage lists every team, oldest first, a page at a time (WBS-3.1,
// FR-15). The search is a prefix of the team name, as admin-api does it.
export function TeamsPage() {
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [teams, setTeams] = useState<Team[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const inFlight = useRef<AbortController | null>(null);

  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim().toLowerCase()), searchDelay);
    return () => clearTimeout(t);
  }, [search]);

  const load = (pageToken?: string) => {
    inFlight.current?.abort();
    const ctrl = new AbortController();
    inFlight.current = ctrl;
    setLoading(true);
    setError(null);
    listTeams({ query, pageToken, signal: ctrl.signal }).then(
      (page) => {
        if (ctrl.signal.aborted) return;
        setTeams((prev) => (pageToken ? [...prev, ...page.teams] : page.teams));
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
    setTeams([]);
    setNext(undefined);
    load();
    return () => inFlight.current?.abort();
    // load reads the query listed here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query]);

  return (
    <section className="admin-page">
      <header className="admin-page-header admin-page-header-row">
        <div>
          <h1>Teams</h1>
          <p className="g2-muted">Groups of users. Repositories can be shared with a team in Dash.</p>
        </div>
        <Link to="/teams/new" className="g2-button g2-primary">
          New team
        </Link>
      </header>

      <div className="admin-filters" role="search">
        <label className="admin-search">
          <span className="admin-sr-only">Search teams</span>
          <input
            type="search"
            placeholder="Team name starts with…"
            autoComplete="off"
            spellCheck={false}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </label>
      </div>

      {teams.length > 0 && (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Description</th>
              <th scope="col">Members</th>
              <th scope="col">Created</th>
            </tr>
          </thead>
          <tbody>
            {teams.map((t) => (
              <tr key={t.id}>
                <td>
                  <Link to={`/teams/${t.id}`} className="admin-strong-link">
                    {t.name}
                  </Link>
                </td>
                <td className="admin-break g2-muted">{t.description}</td>
                <td>{t.member_count}</td>
                <td className="g2-muted admin-nowrap" title={fullDate(t.created_at)}>
                  {timeAgo(t.created_at)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {!loading && !error && teams.length === 0 && (
        <div className="admin-empty">
          <p>{query ? "No team name starts with that." : "There are no teams yet."}</p>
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
