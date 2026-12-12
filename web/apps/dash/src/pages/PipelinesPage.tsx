import { ApiError, listBranches, listPipelines, runPipeline, type Pipeline, type RepoName } from "@git2/api";
import { useRef, useState, type FormEvent } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { canWrite, duration, isFinal, newKey, refName, stageStatus, StatusBadge, StatusIcon } from "../components/PipelineBits";
import { ErrorView, Loading } from "../components/Status";
import { formError } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";
import { commitLink, pipelineLink, pipelinesLink, shortId, shortSha } from "../lib/paths";
import { useApi } from "../lib/useApi";
import { usePolled } from "../lib/usePolled";
import { useRepo } from "../repo/RepoContext";

// While a pipeline on the first page runs, the page asks again this often;
// otherwise less often, so that a new push's pipeline still shows up.
const POLL_MS = 5000;
export const IDLE_POLL_MS = 10_000;

// PipelinesPage lists a repository's pipelines, newest first (FR-58),
// optionally of one ref (?ref=refs/heads/main). The first page refreshes
// itself, often while a pipeline on it runs and now and then otherwise, so a
// new pipeline appears without a reload; older pages load on demand. Write
// access adds Run pipeline (FR-60).
export function PipelinesPage() {
  const { name, repository } = useRepo();
  const [search] = useSearchParams();
  const ref = search.get("ref") ?? "";

  const first = usePolled(
    (signal) => listPipelines(name, { ref: ref || undefined, signal }),
    [name, ref],
    (page) => (page.pipelines.some((p) => !isFinal(p.status)) ? POLL_MS : IDLE_POLL_MS),
  );
  const [older, setOlder] = useState<{ ref: string; pipelines: Pipeline[]; next?: string } | null>(null);
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState<ApiError | null>(null);

  if (first.state.status === "loading") return <Loading />;
  if (first.state.status === "error") return <ErrorView error={first.state.error} />;

  const page = first.state.data;
  const extra = older?.ref === ref ? older : null;
  const pipelines = [...page.pipelines, ...(extra?.pipelines ?? [])];
  const next = extra ? extra.next : (page.next_page_token ?? undefined);

  const loadMore = () => {
    setLoadingMore(true);
    setMoreError(null);
    listPipelines(name, { ref: ref || undefined, pageToken: next }).then(
      (p) => {
        setOlder({ ref, pipelines: [...(extra?.pipelines ?? []), ...p.pipelines], next: p.next_page_token ?? undefined });
        setLoadingMore(false);
      },
      (err: unknown) => {
        setMoreError(err instanceof ApiError ? err : new ApiError(0, String(err)));
        setLoadingMore(false);
      },
    );
  };

  const writer = canWrite(repository);
  return (
    <section className="dash-page">
      {(ref || writer) && (
        <div className="dash-toolbar dash-pipelines-toolbar">
          {ref ? (
            <span>
              Pipelines of <code>{refName(ref)}</code>{" "}
              <Link to={pipelinesLink(name)} className="g2-muted">
                (show all)
              </Link>
            </span>
          ) : (
            <span />
          )}
          {writer && (
            <RunPipeline
              name={name}
              initial={ref.startsWith("refs/heads/") ? refName(ref) : repository.default_branch}
            />
          )}
        </div>
      )}
      {pipelines.length === 0 ? (
        <div className="dash-empty">
          <h2>No pipelines yet</h2>
          <p className="g2-muted">
            A push starts a pipeline when the commit has a <code>.git2-ci.yml</code> file.
          </p>
        </div>
      ) : (
        <ul className="dash-list">
          {pipelines.map((p) => (
            <PipelineRow key={p.id} name={name} pipeline={p} />
          ))}
        </ul>
      )}
      {moreError && <ErrorView error={moreError} />}
      {loadingMore && <Loading />}
      {!loadingMore && next && (
        <button type="button" className="g2-button" onClick={loadMore}>
          Load more
        </button>
      )}
    </section>
  );
}

function PipelineRow({ name, pipeline: p }: { name: RepoName; pipeline: Pipeline }) {
  const took = duration(p.started_at, p.finished_at);
  const by = p.triggered_by?.username;
  return (
    <li className="dash-list-row dash-pipeline-row">
      <div className="dash-pipeline-main">
        <StatusBadge status={p.status} />
        <Link to={pipelineLink(name, p.id)} className="dash-repo-name">
          Pipeline {shortId(p.id)}
        </Link>
        <p className="g2-muted">
          <Link to={pipelinesLink(name, p.ref)}>{refName(p.ref)}</Link> ·{" "}
          <Link to={commitLink(name, p.commit_sha)} className="dash-sha">
            {shortSha(p.commit_sha)}
          </Link>{" "}
          · {p.trigger === "manual" ? "run" : "pushed"}
          {by ? ` by ${by}` : ""} <span title={fullDate(p.created_at)}>{timeAgo(p.created_at)}</span>
          {took ? ` · ${took}` : ""}
        </p>
      </div>
      <ol className="dash-stage-dots" aria-label="Stages">
        {p.stages.map((s) => (
          <li key={s.name}>
            <StatusIcon status={stageStatus(s)} title={`${s.name}: ${stageStatus(s)}`} />
          </li>
        ))}
      </ol>
    </li>
  );
}

// RunPipeline starts a pipeline on a branch's newest commit and opens it.
// The branch list is loaded when the form opens. One Idempotency-Key per
// click, so a repeated request starts nothing new.
function RunPipeline({ name, initial }: { name: RepoName; initial: string }) {
  const [open, setOpen] = useState(false);
  if (!open) {
    return (
      <button type="button" className="g2-button g2-primary" onClick={() => setOpen(true)}>
        Run pipeline
      </button>
    );
  }
  return <RunPipelineForm name={name} initial={initial} onCancel={() => setOpen(false)} />;
}

function RunPipelineForm({ name, initial, onCancel }: { name: RepoName; initial: string; onCancel: () => void }) {
  const navigate = useNavigate();
  const branches = useApi((signal) => listBranches(name, { pageSize: 100, signal }), [name]);
  const [branch, setBranch] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  const names = branches.status === "ok" ? branches.data.branches.map((b) => b.name) : [];
  const options = branch && !names.includes(branch) ? [branch, ...names] : names;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      key.current ??= newKey();
      const p = await runPipeline(name, `refs/heads/${branch}`, key.current);
      key.current = null;
      navigate(pipelineLink(name, p.id));
    } catch (err) {
      setError(formError(err));
      setBusy(false);
    }
  }

  return (
    <form className="dash-run-form" onSubmit={onSubmit}>
      <label htmlFor="run-branch">Branch</label>
      <select
        id="run-branch"
        value={branch}
        onChange={(e) => {
          setBranch(e.target.value);
          key.current = null;
        }}
        disabled={branches.status === "loading"}
      >
        {options.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
      <button type="submit" className="g2-button g2-primary" disabled={busy || branch === ""}>
        {busy ? "Starting…" : "Run"}
      </button>
      <button type="button" className="g2-button" onClick={onCancel} disabled={busy}>
        Cancel
      </button>
      {error && (
        <span className="dash-inline-error" role="alert">
          {error}
        </span>
      )}
    </form>
  );
}
