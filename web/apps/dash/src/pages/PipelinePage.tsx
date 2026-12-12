import { cancelPipeline, getPipeline, retryPipeline, type Pipeline, type RepoName } from "@git2/api";
import { useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import {
  canWrite,
  duration,
  failureText,
  isFinal,
  newKey,
  refName,
  stageStatus,
  StatusBadge,
  StatusIcon,
} from "../components/PipelineBits";
import { Await } from "../components/Status";
import { formError } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";
import { commitLink, jobLink, pipelineLink, pipelinesLink, shortId, shortSha } from "../lib/paths";
import { usePolled } from "../lib/usePolled";
import { useRepo } from "../repo/RepoContext";

// While the pipeline runs, the page asks again this often.
const POLL_MS = 3000;

// PipelinePage shows one pipeline as its stage graph (FR-58), with cancel
// and run-again for write access (FR-60).
export function PipelinePage() {
  const { name, repository } = useRepo();
  const { id = "" } = useParams();
  const polled = usePolled(
    (signal) => getPipeline(name, id, signal),
    [name, id],
    (p) => (isFinal(p.status) ? null : POLL_MS),
  );

  return (
    <Await state={polled.state} notFound="This pipeline does not exist.">
      {(p) => (
        <section className="dash-page">
          <header className="dash-page-header-row">
            <div>
              <h2 className="dash-pipeline-title">
                <StatusBadge status={p.status} /> Pipeline {shortId(p.id)}
              </h2>
              <PipelineMeta name={name} pipeline={p} />
            </div>
            {canWrite(repository) && <PipelineActions name={name} pipeline={p} onChange={polled.replace} />}
          </header>
          {p.error_message && (
            <p className="g2-error" role="alert">
              {p.error_message}
            </p>
          )}
          <StageGraph name={name} pipeline={p} />
        </section>
      )}
    </Await>
  );
}

function PipelineMeta({ name, pipeline: p }: { name: RepoName; pipeline: Pipeline }) {
  const took = duration(p.started_at, p.finished_at);
  const by = p.triggered_by?.username;
  return (
    <p className="g2-muted">
      <Link to={pipelinesLink(name, p.ref)}>{refName(p.ref)}</Link> ·{" "}
      <Link to={commitLink(name, p.commit_sha)} className="dash-sha">
        {shortSha(p.commit_sha)}
      </Link>{" "}
      · {p.trigger === "manual" ? "run" : "pushed"}
      {by ? ` by ${by}` : ""} <span title={fullDate(p.created_at)}>{timeAgo(p.created_at)}</span>
      {took ? ` · ${isFinal(p.status) ? "took" : "running for"} ${took}` : ""}
    </p>
  );
}

// PipelineActions: cancel while it runs, run again once it has finished.
// One Idempotency-Key per click, so a repeated request starts nothing new.
function PipelineActions({
  name,
  pipeline: p,
  onChange,
}: {
  name: RepoName;
  pipeline: Pipeline;
  onChange: (p: Pipeline) => void;
}) {
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  const run = (action: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    action().then(
      () => setBusy(false),
      (err: unknown) => {
        setError(formError(err));
        setBusy(false);
      },
    );
  };

  const cancel = () => run(async () => onChange(await cancelPipeline(name, p.id)));
  const retry = () =>
    run(async () => {
      key.current ??= newKey();
      const created = await retryPipeline(name, p.id, key.current);
      key.current = null;
      navigate(pipelineLink(name, created.id));
    });

  return (
    <div className="dash-form-actions">
      {isFinal(p.status) ? (
        <button type="button" className="g2-button" onClick={retry} disabled={busy}>
          Run again
        </button>
      ) : (
        <button type="button" className="g2-button dash-danger" onClick={cancel} disabled={busy}>
          Cancel
        </button>
      )}
      {error && (
        <span className="dash-inline-error" role="alert">
          {error}
        </span>
      )}
    </div>
  );
}

// StageGraph shows the stages left to right, each with its jobs.
function StageGraph({ name, pipeline: p }: { name: RepoName; pipeline: Pipeline }) {
  if (p.stages.length === 0) return null;
  return (
    <ol className="dash-stages" aria-label="Stages">
      {p.stages.map((s) => (
        <li key={s.name} className="dash-stage">
          <h3>
            <StatusIcon status={stageStatus(s)} /> {s.name}
          </h3>
          <ul>
            {s.jobs.map((j) => {
              const took = duration(j.started_at, j.finished_at);
              return (
                <li key={j.id}>
                  <Link to={jobLink(name, j.id)} className="dash-job-card">
                    <StatusIcon status={j.status} />
                    <span className="dash-job-name">{j.name}</span>
                    {took && <span className="g2-muted dash-job-time">{took}</span>}
                  </Link>
                  {j.failure_reason && (
                    <p className="dash-job-reason">{failureText(j.failure_reason, j.exit_code)}</p>
                  )}
                </li>
              );
            })}
          </ul>
        </li>
      ))}
    </ol>
  );
}
