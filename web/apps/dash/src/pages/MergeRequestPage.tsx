import {
  ApiError,
  approveMergeRequest,
  getMergeRequest,
  getMergeRequestDiff,
  mergeMergeRequest,
  unapproveMergeRequest,
  updateMergeRequest,
  type MergeRequestDetail,
  type MergeStatus,
  type MergeStrategy,
  type RepoName,
} from "@git2/api";
import { useAuth } from "@git2/ui";
import { useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import {
  Branches,
  ChangeList,
  CommitList,
  MergeRequestEvent,
  mergeStatusText,
  mrRef,
  StateBadge,
} from "../components/MergeRequestBits";
import { canWrite, isFinal, StatusBadge } from "../components/PipelineBits";
import { Await } from "../components/Status";
import { formError } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";
import { commitLink, mergeRequestLink, pipelineLink, shortId, shortSha, type MergeRequestTab } from "../lib/paths";
import { useApi } from "../lib/useApi";
import { usePolled } from "../lib/usePolled";
import { useRepo } from "../repo/RepoContext";

// While the source branch's pipeline runs, the page asks again this often.
const POLL_MS = 5000;

const tabs: { value: MergeRequestTab; label: string }[] = [
  { value: "overview", label: "Overview" },
  { value: "commits", label: "Commits" },
  { value: "changes", label: "Changes" },
];

function tabOf(v: string | null): MergeRequestTab {
  return tabs.some((t) => t.value === v) ? (v as MergeRequestTab) : "overview";
}

// MergeRequestPage shows one merge request: its description, approvals and
// merge box, and its commits and changes, read live from the branches
// (FR-39 to FR-43).
export function MergeRequestPage() {
  const { name, repository } = useRepo();
  const { number: raw = "" } = useParams();
  const number = /^[1-9]\d{0,9}$/.test(raw) ? Number(raw) : 0;
  const [search] = useSearchParams();
  const tab = tabOf(search.get("tab"));
  const polled = usePolled(
    (signal) =>
      number > 0 ? getMergeRequest(name, number, signal) : Promise.reject(new ApiError(404, "merge request not found")),
    [name, number],
    (mr) => (mr.state === "open" && mr.pipeline && !isFinal(mr.pipeline.status) ? POLL_MS : null),
  );

  return (
    <Await state={polled.state} notFound="This merge request does not exist.">
      {(mr) => (
        <section className="dash-page">
          <header className="dash-page-header">
            <h1 className="dash-mr-title">
              {mr.title} <span className="g2-muted">{mrRef(mr.number)}</span>
            </h1>
            <p className="dash-mr-meta">
              <StateBadge state={mr.state} /> <Branches source={mr.source_branch} target={mr.target_branch} /> ·{" "}
              <MergeRequestEvent mr={mr} />
            </p>
          </header>
          <nav className="dash-tabs" aria-label="Merge request">
            {tabs.map((t) => (
              <Link key={t.value} to={mergeRequestLink(name, mr.number, t.value)} aria-current={t.value === tab ? "page" : undefined}>
                {t.label}
              </Link>
            ))}
          </nav>
          {tab === "overview" ? (
            <Overview
              name={name}
              mr={mr}
              writer={canWrite(repository)}
              onChange={polled.replace}
              reload={polled.reload}
            />
          ) : (
            <DiffTab name={name} mr={mr} tab={tab} />
          )}
        </section>
      )}
    </Await>
  );
}

interface MRProps {
  name: RepoName;
  mr: MergeRequestDetail;
}

interface ActionProps extends MRProps {
  writer: boolean;
  // onChange shows the merge request an action answered with.
  onChange: (mr: MergeRequestDetail) => void;
  reload: () => void;
}

// useAction runs one button's request at a time and keeps its error.
function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = (action: () => Promise<void>, explain: (err: unknown) => string = formError) => {
    setBusy(true);
    setError(null);
    action().then(
      () => setBusy(false),
      (err: unknown) => {
        setError(explain(err));
        setBusy(false);
      },
    );
  };
  return { busy, error, run };
}

function Overview(props: ActionProps) {
  const { name, mr, writer } = props;
  return (
    <>
      <div className="dash-box">
        <div className="dash-box-header">
          <span>
            <strong>{mr.author?.username ?? "A former user"}</strong>{" "}
            <span className="g2-muted">
              opened this <span title={fullDate(mr.created_at)}>{timeAgo(mr.created_at)}</span>
            </span>
          </span>
        </div>
        {mr.description.trim() ? (
          <div className="dash-mr-description">{mr.description}</div>
        ) : (
          <p className="dash-box-message g2-muted">No description.</p>
        )}
      </div>

      {mr.state === "open" && mr.merge_status && <MergeBox {...props} status={mr.merge_status} />}
      {mr.state === "merged" && <Merged name={name} mr={mr} />}
      {mr.state === "closed" && (
        <p className="g2-notice">
          Closed{mr.closed_by ? ` by ${mr.closed_by.username}` : ""}
          {mr.closed_at ? ` ${timeAgo(mr.closed_at)}` : ""}. Reopen it to merge.
        </p>
      )}
      <Approvals {...props} />
      {writer && mr.state !== "merged" && <StateActions {...props} />}
    </>
  );
}

const strategies: { value: MergeStrategy; label: string; hint: string }[] = [
  { value: "merge_commit", label: "Merge commit", hint: "Adds a commit with both branches as parents." },
  { value: "squash", label: "Squash", hint: "Adds one commit with all the changes." },
  {
    value: "fast_forward",
    label: "Fast-forward",
    hint: "Moves the target branch to the source commit; only when the target has no other commits.",
  },
];

const strategyNames: Record<MergeStrategy, string> = {
  merge_commit: "a merge commit",
  squash: "squash",
  fast_forward: "fast-forward",
};

// MergeBox says whether the merge request can be merged now and why not
// (FR-43), warns about a failed pipeline without blocking (FR-59), and
// merges with the chosen strategy (FR-42). The merge carries the source
// commit shown here, so new commits pushed meanwhile are never merged
// unseen.
function MergeBox({ name, mr, writer, onChange, reload, status: ms }: ActionProps & { status: MergeStatus }) {
  const [strategy, setStrategy] = useState<MergeStrategy>("merge_commit");
  const [message, setMessage] = useState("");
  const { busy, error, run } = useAction();

  const why = mergeStatusText(ms);
  const blocked = !writer
    ? "You need write access to the repository to merge."
    : (why ??
      (strategy === "fast_forward" && !ms.can_fast_forward
        ? "The target branch has commits the source branch does not have; choose another strategy."
        : null));

  const merge = () =>
    run(
      async () => {
        onChange(
          await mergeMergeRequest(name, mr.number, {
            strategy,
            sha: ms.source_sha ?? "",
            message: strategy === "fast_forward" ? undefined : message.trim() || undefined,
          }),
        );
      },
      (err) => {
        if (err instanceof ApiError && err.status >= 500) {
          // The merge may have happened; the next read tells.
          reload();
          return "The answer was lost. The page was reloaded to show whether the merge happened.";
        }
        if (err instanceof ApiError && err.status === 409) reload();
        return formError(err);
      },
    );

  return (
    <div className="dash-box dash-mr-merge">
      <PipelineLine name={name} mr={mr} />
      <div className="dash-mr-merge-body">
        {why ? (
          <p className="dash-mr-blocked" id="mr-merge-why">
            {why}
          </p>
        ) : (
          <p>
            <strong>Ready to merge.</strong>{" "}
            <span className="g2-muted">
              Source at{" "}
              {ms.source_sha && (
                <Link to={commitLink(name, ms.source_sha)} className="dash-sha">
                  {shortSha(ms.source_sha)}
                </Link>
              )}
            </span>
          </p>
        )}
        {ms.conflicts.length > 0 && (
          <ul className="dash-mr-conflicts" aria-label="Files with conflicts">
            {ms.conflicts.map((path) => (
              <li key={path}>
                <code>{path}</code>
              </li>
            ))}
            {ms.conflicts_truncated && <li className="g2-muted">and more</li>}
          </ul>
        )}

        {writer && ms.status === "clean" && (
          <fieldset className="dash-mr-strategies">
            <legend>Merge with</legend>
            {strategies.map((s) => (
              <label key={s.value}>
                <input
                  type="radio"
                  name="strategy"
                  value={s.value}
                  checked={strategy === s.value}
                  disabled={s.value === "fast_forward" && !ms.can_fast_forward}
                  onChange={() => setStrategy(s.value)}
                />{" "}
                {s.label} <span className="g2-muted">{s.hint}</span>
              </label>
            ))}
          </fieldset>
        )}
        {writer && ms.status === "clean" && strategy !== "fast_forward" && (
          <div className="dash-field">
            <label htmlFor="mr-message">
              Commit message <span className="g2-muted">(optional)</span>
            </label>
            <textarea
              id="mr-message"
              rows={3}
              placeholder="Leave empty for the default message"
              value={message}
              onChange={(e) => setMessage(e.target.value)}
            />
          </div>
        )}

        <div className="dash-form-actions">
          <button
            type="button"
            className="g2-button g2-primary"
            onClick={merge}
            disabled={busy || blocked !== null}
            aria-describedby={blocked ? "mr-merge-why" : undefined}
          >
            {busy ? "Merging…" : "Merge"}
          </button>
          {blocked && blocked !== why && (
            <span id="mr-merge-why" className="g2-muted">
              {blocked}
            </span>
          )}
          {error && (
            <span className="dash-inline-error" role="alert">
              {error}
            </span>
          )}
        </div>
      </div>
    </div>
  );
}

// PipelineLine shows the source branch's newest pipeline. A failed one is
// a warning, not a block (FR-59).
function PipelineLine({ name, mr }: MRProps) {
  const p = mr.pipeline;
  if (!p) return null;
  const older = mr.merge_status?.source_sha && p.commit_sha !== mr.merge_status.source_sha;
  return (
    <div className="dash-mr-pipeline">
      <p>
        <StatusBadge status={p.status} /> Pipeline{" "}
        <Link to={pipelineLink(name, p.id)}>{shortId(p.id)}</Link> for{" "}
        <Link to={commitLink(name, p.commit_sha)} className="dash-sha">
          {shortSha(p.commit_sha)}
        </Link>
        {older && <span className="g2-muted"> (an older commit)</span>}
      </p>
      {p.status === "failed" && (
        <p className="g2-notice">The latest pipeline failed. Merging is still possible; check the failure first.</p>
      )}
    </div>
  );
}

function Merged({ name, mr }: MRProps) {
  return (
    <div className="dash-box">
      <p className="dash-box-message">
        <StateBadge state="merged" /> <strong>{mr.merged_by?.username ?? "Someone"}</strong> merged{" "}
        <code>{mr.source_branch}</code> into <code>{mr.target_branch}</code>
        {mr.merge_strategy ? ` with ${strategyNames[mr.merge_strategy]}` : ""}
        {mr.merged_at && (
          <>
            {" "}
            <span title={fullDate(mr.merged_at)}>{timeAgo(mr.merged_at)}</span>
          </>
        )}
        {mr.merge_commit_sha && (
          <>
            {" "}
            ·{" "}
            <Link to={commitLink(name, mr.merge_commit_sha)} className="dash-sha">
              {shortSha(mr.merge_commit_sha)}
            </Link>
          </>
        )}
      </p>
    </div>
  );
}

// Approvals lists who approved which commit (FR-41). An approval of an
// older commit than the source's current one is marked as such. Approvals
// do not block merging until branch rules come (FR-36).
function Approvals({ name, mr, writer, onChange }: ActionProps) {
  const { user } = useAuth();
  const { busy, error, run } = useAction();
  const current = mr.merge_status?.source_sha ?? null;
  const mine = mr.approvals.find((a) => a.user && a.user.username === user?.username);
  const isAuthor = !!user && mr.author?.username === user.username;
  const canApprove = writer && mr.state === "open" && !isAuthor && current !== null;

  const approve = () => run(async () => onChange(await approveMergeRequest(name, mr.number)));
  const withdraw = () => run(async () => onChange(await unapproveMergeRequest(name, mr.number)));

  return (
    <div className="dash-box">
      <div className="dash-box-header">
        <strong>Approvals</strong>
        {canApprove &&
          (mine && mine.sha === current ? (
            <button type="button" className="g2-button" onClick={withdraw} disabled={busy}>
              Withdraw approval
            </button>
          ) : (
            <button type="button" className="g2-button" onClick={approve} disabled={busy}>
              {mine ? "Approve again" : "Approve"}
            </button>
          ))}
      </div>
      {mr.approvals.length === 0 ? (
        <p className="dash-box-message g2-muted">No approvals yet.</p>
      ) : (
        <ul className="dash-mr-approvals">
          {mr.approvals.map((a) => (
            <li key={`${a.user?.id ?? "gone"}-${a.created_at}`}>
              <span className="dash-ci-success" aria-hidden="true">
                ✓
              </span>{" "}
              <strong>{a.user?.username ?? "A former user"}</strong> approved
              {current && a.sha !== current && <span className="g2-muted"> an earlier commit ({shortSha(a.sha)})</span>}{" "}
              <span className="g2-muted" title={fullDate(a.created_at)}>
                {timeAgo(a.created_at)}
              </span>
            </li>
          ))}
        </ul>
      )}
      {isAuthor && mr.state === "open" && (
        <p className="dash-box-message g2-muted">You cannot approve your own merge request.</p>
      )}
      {error && (
        <p className="dash-box-message dash-inline-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function StateActions({ name, mr, onChange }: ActionProps) {
  const { busy, error, run } = useAction();
  const closing = mr.state === "open";
  const change = () =>
    run(async () => onChange(await updateMergeRequest(name, mr.number, { state: closing ? "closed" : "open" })));
  return (
    <div className="dash-form-actions">
      <button type="button" className={closing ? "g2-button dash-danger" : "g2-button"} onClick={change} disabled={busy}>
        {closing ? "Close merge request" : "Reopen merge request"}
      </button>
      {error && (
        <span className="dash-inline-error" role="alert">
          {error}
        </span>
      )}
    </div>
  );
}

// DiffTab shows the commits or the changes. They load again when the
// source moves or the merge request is merged.
function DiffTab({ name, mr, tab }: MRProps & { tab: MergeRequestTab }) {
  const key = mr.state === "merged" ? "merged" : (mr.merge_status?.source_sha ?? "");
  const state = useApi((signal) => getMergeRequestDiff(name, mr.number, signal), [name, mr.number, key]);
  return (
    <Await state={state} notFound="A branch of this merge request no longer exists, so its changes cannot be shown.">
      {(c) =>
        tab === "commits" ? (
          <>
            {c.commits_truncated && <p className="g2-notice">Only the newest 250 commits are listed.</p>}
            {c.commits.length === 0 ? (
              <p className="dash-empty g2-muted">The target branch already has every commit of the source branch.</p>
            ) : (
              <CommitList name={name} commits={c.commits} />
            )}
          </>
        ) : (
          <ChangeList name={name} comparison={c} />
        )
      }
    </Await>
  );
}
