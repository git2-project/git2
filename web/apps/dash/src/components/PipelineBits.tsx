import type { FailureReason, JobStatus, PipelineStatus, Repository, Stage } from "@git2/api";

// Small pieces shared by the pipeline, job and pipeline-list pages.

export type CIStatus = PipelineStatus | JobStatus;

const labels: Record<CIStatus, string> = {
  created: "Waiting",
  pending: "Pending",
  running: "Running",
  success: "Passed",
  failed: "Failed",
  canceled: "Canceled",
  skipped: "Skipped",
};

const icons: Record<CIStatus, string> = {
  created: "○",
  pending: "○",
  running: "◐",
  success: "✓",
  failed: "✕",
  canceled: "⊘",
  skipped: "»",
};

// isFinal says whether a pipeline or job can still change on its own.
export function isFinal(status: CIStatus): boolean {
  return status !== "created" && status !== "pending" && status !== "running";
}

export function StatusIcon({ status, title }: { status: CIStatus; title?: string }) {
  return (
    <span className={`dash-ci-icon dash-ci-${status}`} role="img" aria-label={title ?? labels[status]} title={title ?? labels[status]}>
      {icons[status]}
    </span>
  );
}

export function StatusBadge({ status }: { status: CIStatus }) {
  return (
    <span className={`dash-ci-badge dash-ci-${status}`}>
      <span aria-hidden="true">{icons[status]}</span> {labels[status]}
    </span>
  );
}

const reasons: Record<FailureReason, string> = {
  script_failure: "The script failed",
  timeout: "The job ran longer than its timeout",
  runner_lost: "The runner stopped answering",
  image_pull_failure: "The image could not be pulled",
  runner_system_failure: "The runner's system failed",
};

// failureText explains why a job failed (FR-61).
export function failureText(reason: FailureReason, exitCode: number | null): string {
  const text = reasons[reason];
  return reason === "script_failure" && exitCode !== null ? `${text} with exit code ${exitCode}` : text;
}

// refName shortens refs/heads/main to main and refs/tags/v1 to v1.
export function refName(ref: string): string {
  return ref.replace(/^refs\/(heads|tags)\//, "");
}

// duration formats the time between start and finish, or until now while
// it runs: "45s", "3m 05s", "1h 02m".
export function duration(startedAt: string | null, finishedAt: string | null, now = Date.now()): string | null {
  if (!startedAt) return null;
  const end = finishedAt ? new Date(finishedAt).getTime() : now;
  const s = Math.max(0, Math.round((end - new Date(startedAt).getTime()) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, "0")}m`;
}

// stageStatus sums up a stage's jobs: the worst finished result once all
// are done, running while any runs.
export function stageStatus(stage: Stage): CIStatus {
  const st = stage.jobs.map((j) => j.status);
  if (st.length === 0) return "skipped";
  for (const s of ["running", "pending", "created"] as const) if (st.includes(s)) return s;
  for (const s of ["failed", "canceled"] as const) if (st.includes(s)) return s;
  return st.every((s) => s === "skipped") ? "skipped" : "success";
}

// canWrite: cancel and retry need write; dash-api refuses them below that.
export function canWrite(repository: Repository): boolean {
  return repository.permission === "write" || repository.permission === "maintain";
}

// newKey is one Idempotency-Key, made once per click.
export function newKey(): string {
  return typeof crypto !== "undefined" && "randomUUID" in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}
