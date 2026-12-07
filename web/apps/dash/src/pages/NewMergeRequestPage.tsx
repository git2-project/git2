import { compareRefs, createMergeRequest, listBranches, type Comparison, type RepoName } from "@git2/api";
import { useState, type FormEvent } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { ChangeList, CommitList } from "../components/MergeRequestBits";
import { canWrite } from "../components/PipelineBits";
import { ErrorView, Loading } from "../components/Status";
import { formError } from "../lib/errors";
import { mergeRequestLink, mergeRequestsLink } from "../lib/paths";
import { useApi, type ApiState } from "../lib/useApi";
import { useRepo } from "../repo/RepoContext";

// NewMergeRequestPage opens a merge request (FR-38): pick the source and
// target branch, see what the merge would bring, then give it a title. The
// chosen branches live in the URL (?source=&target=), so the page can be
// linked to.
export function NewMergeRequestPage() {
  const { name, repository } = useRepo();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const source = search.get("source") ?? "";
  const target = search.get("target") ?? repository.default_branch;

  // Only the first 100 branches are offered; more need a search (later).
  const branches = useApi((signal) => listBranches(name, { pageSize: 100, signal }), [name]);
  const ready = source !== "" && target !== "" && source !== target;
  const comparison = useApi(
    (signal) =>
      ready ? compareRefs(name, `refs/heads/${target}`, `refs/heads/${source}`, signal) : Promise.resolve(null),
    [name, source, target],
  );

  const [title, setTitle] = useState<string | null>(null);
  const [description, setDescription] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const cmp = comparison.status === "ok" ? comparison.data : null;
  const shownTitle = title ?? suggestTitle(source, cmp);
  const writer = canWrite(repository);
  const canCreate = writer && ready && cmp !== null && cmp.ahead_by > 0 && shownTitle.trim() !== "" && !submitting;

  const pick = (key: "source" | "target", value: string) => {
    const next = new URLSearchParams(search);
    next.set(key, value);
    setSearch(next, { replace: true });
    setError(null);
  };

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!canCreate) return;
    setSubmitting(true);
    setError(null);
    try {
      const mr = await createMergeRequest(name, {
        title: shownTitle.trim(),
        description: description.trim(),
        source_branch: source,
        target_branch: target,
      });
      navigate(mergeRequestLink(name, mr.number));
    } catch (err) {
      setError(formError(err));
      setSubmitting(false);
    }
  }

  const names = branches.status === "ok" ? branches.data.branches.map((b) => b.name) : [];
  return (
    <section className="dash-page">
      <header className="dash-page-header">
        <h1>New merge request</h1>
        <p className="g2-muted">Choose the branch with your changes and the branch to merge them into.</p>
      </header>

      {branches.status === "error" && <ErrorView error={branches.error} />}
      {branches.status === "loading" && <Loading />}
      {branches.status === "ok" && (
        <form className="dash-form" onSubmit={onSubmit} noValidate>
          {!writer && <p className="g2-notice">You need write access to the repository to open a merge request.</p>}
          {error && (
            <p className="g2-error" role="alert">
              {error}
            </p>
          )}
          <div className="dash-mr-pick">
            <BranchSelect id="mr-source" label="Source branch" value={source} names={names} onChange={(v) => pick("source", v)} />
            <span className="dash-mr-arrow" aria-hidden="true">
              →
            </span>
            <BranchSelect id="mr-target" label="Target branch" value={target} names={names} onChange={(v) => pick("target", v)} />
          </div>

          {source !== "" && source === target && <p className="g2-notice">Choose two different branches.</p>}
          {ready && <ComparisonStatus state={comparison} source={source} target={target} />}

          {cmp && cmp.ahead_by > 0 && (
            <>
              <div className="dash-field">
                <label htmlFor="mr-title">Title</label>
                <input
                  id="mr-title"
                  maxLength={255}
                  required
                  value={shownTitle}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </div>
              <div className="dash-field">
                <label htmlFor="mr-description">
                  Description <span className="g2-muted">(optional)</span>
                </label>
                <textarea
                  id="mr-description"
                  rows={6}
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </div>
              <div className="dash-form-actions">
                <button type="submit" className="g2-button g2-primary" disabled={!canCreate}>
                  {submitting ? "Creating…" : "Create merge request"}
                </button>
                <Link to={mergeRequestsLink(name)} className="g2-button">
                  Cancel
                </Link>
              </div>
              <Preview name={name} comparison={cmp} />
            </>
          )}
        </form>
      )}
    </section>
  );
}

function BranchSelect({
  id,
  label,
  value,
  names,
  onChange,
}: {
  id: string;
  label: string;
  value: string;
  names: string[];
  onChange: (v: string) => void;
}) {
  // A branch from the URL that is not among the first 100 stays choosable.
  const options = value && !names.includes(value) ? [value, ...names] : names;
  return (
    <div className="dash-field">
      <label htmlFor={id}>{label}</label>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
        {value === "" && <option value="">Choose a branch</option>}
        {options.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
    </div>
  );
}

function ComparisonStatus({
  state,
  source,
  target,
}: {
  state: ApiState<Comparison | null>;
  source: string;
  target: string;
}) {
  if (state.status === "loading") return <Loading label="Comparing…" />;
  if (state.status === "error") {
    const err = state.error;
    const text =
      err.status === 404
        ? "One of the branches no longer exists."
        : err.status === 409
          ? "The branches have no common history, so they cannot be merged."
          : null;
    return text ? (
      <p className="g2-error" role="alert">
        {text}
      </p>
    ) : (
      <ErrorView error={err} />
    );
  }
  if (state.data && state.data.ahead_by === 0) {
    return (
      <p className="g2-notice">
        <code>{target}</code> already has every commit of <code>{source}</code>; there is nothing to merge.
      </p>
    );
  }
  return null;
}

// Preview shows what the merge would bring: its commits and changes.
function Preview({ name, comparison: c }: { name: RepoName; comparison: Comparison }) {
  return (
    <div className="dash-page">
      <h2 className="dash-mr-section">
        {c.ahead_by} {c.ahead_by === 1 ? "commit" : "commits"}
      </h2>
      {c.commits_truncated && <p className="g2-notice">Only the newest 250 commits are listed.</p>}
      <CommitList name={name} commits={c.commits} />
      <ChangeList name={name} comparison={c} />
    </div>
  );
}

// suggestTitle: the commit's title when there is one commit, otherwise the
// branch name made readable ("feature/add-login" → "Feature/add login").
function suggestTitle(source: string, cmp: Comparison | null): string {
  if (cmp && cmp.commits.length === 1) return cmp.commits[0].title;
  const t = source.replace(/[-_]+/g, " ").trim();
  return t ? t.charAt(0).toUpperCase() + t.slice(1) : "";
}
