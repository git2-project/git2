import { ApiError, listMergeRequests, type MergeRequest, type MergeRequestState, type RepoName } from "@git2/api";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Branches, MergeRequestEvent, mrRef, StateBadge } from "../components/MergeRequestBits";
import { canWrite } from "../components/PipelineBits";
import { Await, ErrorView, Loading } from "../components/Status";
import { mergeRequestLink, mergeRequestsLink, newMergeRequestLink } from "../lib/paths";
import { useApi } from "../lib/useApi";
import { useRepo } from "../repo/RepoContext";

type Filter = MergeRequestState | "all";
const filters: { value: Filter; label: string }[] = [
  { value: "open", label: "Open" },
  { value: "merged", label: "Merged" },
  { value: "closed", label: "Closed" },
  { value: "all", label: "All" },
];

function filterOf(v: string | null): Filter {
  return filters.some((f) => f.value === v) ? (v as Filter) : "open";
}

// MergeRequestsPage lists a repository's merge requests, newest first, by
// state (FR-44): ?state=open (the default), merged, closed or all.
export function MergeRequestsPage() {
  const { name, repository } = useRepo();
  const [search] = useSearchParams();
  const state = filterOf(search.get("state"));
  const first = useApi((signal) => listMergeRequests(name, { state, signal }), [name, state]);

  return (
    <section className="dash-page">
      <div className="dash-toolbar dash-mr-toolbar">
        <nav className="dash-mr-filters" aria-label="Merge request state">
          {filters.map((f) => (
            <Link key={f.value} to={mergeRequestsLink(name, f.value)} aria-current={f.value === state ? "page" : undefined}>
              {f.label}
            </Link>
          ))}
        </nav>
        {canWrite(repository) && (
          <Link to={newMergeRequestLink(name)} className="g2-button g2-primary">
            New merge request
          </Link>
        )}
      </div>
      <Await state={first}>
        {(page) => (
          <MergeRequestList
            key={state}
            name={name}
            state={state}
            first={page.merge_requests}
            next={page.next_page_token ?? undefined}
          />
        )}
      </Await>
    </section>
  );
}

function MergeRequestList({
  name,
  state,
  first,
  next: firstNext,
}: {
  name: RepoName;
  state: Filter;
  first: MergeRequest[];
  next?: string;
}) {
  const [more, setMore] = useState<MergeRequest[]>([]);
  const [next, setNext] = useState(firstNext);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<ApiError | null>(null);

  const loadMore = () => {
    setLoading(true);
    setError(null);
    listMergeRequests(name, { state, pageToken: next }).then(
      (p) => {
        setMore((m) => [...m, ...p.merge_requests]);
        setNext(p.next_page_token ?? undefined);
        setLoading(false);
      },
      (err: unknown) => {
        setError(err instanceof ApiError ? err : new ApiError(0, String(err)));
        setLoading(false);
      },
    );
  };

  const all = [...first, ...more];
  if (all.length === 0) {
    return (
      <div className="dash-empty">
        <h2>{state === "open" ? "No open merge requests" : "No merge requests here"}</h2>
        <p className="g2-muted">A merge request asks to merge the commits of one branch into another.</p>
      </div>
    );
  }
  return (
    <>
      <ul className="dash-list">
        {all.map((mr) => (
          <li key={mr.number} className="dash-list-row dash-mr-row">
            <div className="dash-mr-main">
              <StateBadge state={mr.state} />
              <Link to={mergeRequestLink(name, mr.number)} className="dash-repo-name">
                {mr.title}
              </Link>
              <p className="g2-muted">
                {mrRef(mr.number)} · <Branches source={mr.source_branch} target={mr.target_branch} /> ·{" "}
                <MergeRequestEvent mr={mr} />
              </p>
            </div>
          </li>
        ))}
      </ul>
      {error && <ErrorView error={error} />}
      {loading && <Loading />}
      {!loading && next && (
        <button type="button" className="g2-button" onClick={loadMore}>
          Load more
        </button>
      )}
    </>
  );
}
