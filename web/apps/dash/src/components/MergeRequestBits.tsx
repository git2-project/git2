import type { Commit, Comparison, MergeRequest, MergeRequestState, MergeStatus, RepoName } from "@git2/api";
import { Link } from "react-router-dom";
import { DiffCounts, FileDiffView } from "./DiffView";
import { fullDate, timeAgo } from "../lib/format";
import { commitLink, shortSha } from "../lib/paths";
import { Author } from "../pages/CommitsPage";

// Small pieces shared by the merge request pages.

const stateLabels: Record<MergeRequestState, string> = { open: "Open", merged: "Merged", closed: "Closed" };
const stateIcons: Record<MergeRequestState, string> = { open: "○", merged: "⇢", closed: "⊘" };

export function StateBadge({ state }: { state: MergeRequestState }) {
  return (
    <span className={`dash-mr-badge dash-mr-${state}`}>
      <span aria-hidden="true">{stateIcons[state]}</span> {stateLabels[state]}
    </span>
  );
}

// mrRef shows a merge request's number as !12.
export function mrRef(number: number): string {
  return `!${number}`;
}

// MergeRequestEvent says who did the latest thing to a merge request and
// when: opened, merged or closed.
export function MergeRequestEvent({ mr }: { mr: MergeRequest }) {
  const [verb, who, when] =
    mr.state === "merged" && mr.merged_at
      ? ["merged", mr.merged_by, mr.merged_at]
      : mr.state === "closed" && mr.closed_at
        ? ["closed", mr.closed_by, mr.closed_at]
        : ["opened", mr.author, mr.created_at];
  return (
    <>
      {verb} <span title={fullDate(when)}>{timeAgo(when)}</span>
      {who ? (
        <>
          {" "}
          by <strong>{who.username}</strong>
        </>
      ) : null}
    </>
  );
}

export function Branches({ source, target }: { source: string; target: string }) {
  return (
    <span className="dash-mr-branches">
      <code>{source}</code> <span aria-label="into">→</span> <code>{target}</code>
    </span>
  );
}

// mergeStatusText explains why an open merge request cannot be merged now
// (FR-43); null when it can.
export function mergeStatusText(ms: MergeStatus): string | null {
  switch (ms.status) {
    case "clean":
      return null;
    case "conflicts":
      return "The branches have conflicts. Resolve them in the source branch and push.";
    case "already_merged":
      return "The target branch already has every change of the source branch.";
    case "unrelated":
      return "The branches have no common history.";
    case "missing_branch":
      return "The source or target branch no longer exists.";
  }
}

// CommitList lists commits newest first, like the history page.
export function CommitList({ name, commits }: { name: RepoName; commits: Commit[] }) {
  return (
    <ul className="dash-list">
      {commits.map((c) => (
        <li key={c.sha} className="dash-list-row dash-commit-row">
          <div className="dash-commit-main">
            <Link to={commitLink(name, c.sha)} className="dash-commit-title">
              {c.title}
            </Link>
            <span className="g2-muted">
              <Author signature={c.author} /> committed{" "}
              <span title={fullDate(c.committer.date)}>{timeAgo(c.committer.date)}</span>
            </span>
          </div>
          <Link to={commitLink(name, c.sha)} className="dash-sha">
            {shortSha(c.sha)}
          </Link>
        </li>
      ))}
    </ul>
  );
}

// ChangeList shows a comparison's changed files, as on a commit page; links
// to files go to the head commit.
export function ChangeList({ name, comparison: c }: { name: RepoName; comparison: Comparison }) {
  return (
    <>
      <p className="dash-diff-summary">
        <strong>
          {c.stats.files_changed} {c.stats.files_changed === 1 ? "file" : "files"} changed
        </strong>{" "}
        <DiffCounts additions={c.stats.additions} deletions={c.stats.deletions} />
      </p>
      {c.files_truncated && (
        <p className="g2-notice">More than 300 files changed; only the first 300 are shown. Clone the repository to see the rest.</p>
      )}
      {c.files.map((f) => (
        <FileDiffView key={`${f.old_path}->${f.new_path}`} name={name} sha={c.head_sha} file={f} />
      ))}
    </>
  );
}
