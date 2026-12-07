import { getJob, listArtifacts, retryJob, type JobDetail, type RepoName } from "@git2/api";
import { useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { JobLog } from "../components/JobLog";
import { canWrite, duration, failureText, isFinal, newKey, refName, StatusBadge } from "../components/PipelineBits";
import { Await } from "../components/Status";
import { downloadJobArtifact } from "../lib/download";
import { formError } from "../lib/errors";
import { fileSize, fullDate } from "../lib/format";
import { commitLink, jobLink, pipelineLink, shortId, shortSha } from "../lib/paths";
import { useApi } from "../lib/useApi";
import { usePolled } from "../lib/usePolled";
import { useRepo } from "../repo/RepoContext";

// While the job has not finished, the page asks for its status this often;
// the log itself streams.
const POLL_MS = 3000;

// JobPage shows one job: its live log (FR-56), why it failed (FR-61), its
// artifacts (FR-57) and, for write access, retry (FR-60).
export function JobPage() {
  const { name, repository } = useRepo();
  const { id = "" } = useParams();
  const polled = usePolled(
    (signal) => getJob(name, id, signal),
    [name, id],
    (j) => (isFinal(j.status) ? null : POLL_MS),
  );

  return (
    <Await state={polled.state} notFound="This job does not exist.">
      {(job) => (
        <section className="dash-page">
          <header className="dash-page-header-row">
            <div>
              <h2 className="dash-pipeline-title">
                <StatusBadge status={job.status} /> {job.name}
              </h2>
              <JobMeta name={name} job={job} />
            </div>
            {canWrite(repository) && isFinal(job.status) && job.status !== "skipped" && (
              <RetryButton name={name} job={job} />
            )}
          </header>
          {job.failure_reason && (
            <p className="g2-error" role="alert">
              {failureText(job.failure_reason, job.exit_code)}.
            </p>
          )}
          <JobLog name={name} jobId={job.id} waiting={job.status === "created" || job.status === "pending"} onEnd={polled.reload} />
          {job.status === "success" && <Artifacts name={name} jobId={job.id} />}
        </section>
      )}
    </Await>
  );
}

function JobMeta({ name, job }: { name: RepoName; job: JobDetail }) {
  const took = duration(job.started_at, job.finished_at);
  return (
    <p className="g2-muted">
      Stage {job.stage} of <Link to={pipelineLink(name, job.pipeline.id)}>pipeline {shortId(job.pipeline.id)}</Link> on{" "}
      {refName(job.pipeline.ref)} at{" "}
      <Link to={commitLink(name, job.pipeline.commit_sha)} className="dash-sha">
        {shortSha(job.pipeline.commit_sha)}
      </Link>{" "}
      · <code>{job.image}</code>
      {took ? ` · ${isFinal(job.status) ? "took" : "running for"} ${took}` : ""}
      {job.attempt > 1 && (
        <>
          {" "}
          · attempt {job.attempt}
          {job.retry_of_id && (
            <>
              {" "}
              (<Link to={jobLink(name, job.retry_of_id)}>previous</Link>)
            </>
          )}
        </>
      )}
    </p>
  );
}

function RetryButton({ name, job }: { name: RepoName; job: JobDetail }) {
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  const retry = () => {
    setBusy(true);
    setError(null);
    key.current ??= newKey();
    retryJob(name, job.id, key.current).then(
      (next) => {
        key.current = null;
        setBusy(false);
        navigate(jobLink(name, next.id));
      },
      (err: unknown) => {
        setError(formError(err));
        setBusy(false);
      },
    );
  };

  return (
    <div className="dash-form-actions">
      <button type="button" className="g2-button" onClick={retry} disabled={busy}>
        Retry
      </button>
      {error && (
        <span className="dash-inline-error" role="alert">
          {error}
        </span>
      )}
    </div>
  );
}

// Artifacts lists what the job kept. Only a job whose script succeeded
// keeps any, so the section shows for those alone.
function Artifacts({ name, jobId }: { name: RepoName; jobId: string }) {
  const state = useApi((signal) => listArtifacts(name, jobId, signal), [name, jobId]);
  const [error, setError] = useState<string | null>(null);
  if (state.status !== "ok" || state.data.length === 0) return null;

  const download = (artifact: string) => {
    setError(null);
    downloadJobArtifact(name, jobId, artifact).catch((err: unknown) => setError(formError(err)));
  };

  return (
    <section className="dash-artifacts">
      <h3>Artifacts</h3>
      <ul className="dash-list">
        {state.data.map((a) => (
          <li key={a.name} className="dash-list-row">
            <span>
              <code>{a.name}</code> <span className="g2-muted">{fileSize(a.size)}</span>
            </span>
            <span className="g2-muted" title={fullDate(a.expires_at)}>
              kept until {new Date(a.expires_at).toLocaleDateString()}
            </span>
            <button type="button" className="g2-button" onClick={() => download(a.name)}>
              Download
            </button>
          </li>
        ))}
      </ul>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
    </section>
  );
}
