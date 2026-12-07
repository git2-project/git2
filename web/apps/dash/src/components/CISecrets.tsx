import { ApiError, deleteCISecret, listCISecrets, putCISecret, type CISecret, type RepoName } from "@git2/api";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { formError } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";

// At most this many pages of 100 are listed; a repository with more secrets
// than that is not a case Dash plans for.
const MAX_PAGES = 10;

type ListState =
  | { status: "loading" }
  | { status: "ok"; secrets: CISecret[] }
  | { status: "error"; message: string };

// CISecrets lists a repository's CI secrets and adds, replaces and deletes
// them (FR-62). Values are write-only: once saved, Dash can never show one
// again, so "Update" only lets the user type a new value. dash-api needs
// maintain access; the settings page shows this only to maintainers.
export function CISecrets({ repo }: { repo: RepoName }) {
  const [list, setList] = useState<ListState>({ status: "loading" });
  const [reload, setReload] = useState(0);
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [saving, setSaving] = useState(false);
  const [formMessage, setFormMessage] = useState<{ error: boolean; text: string } | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const valueRef = useRef<HTMLTextAreaElement>(null);
  const { owner, repo: repoName } = repo;

  useEffect(() => {
    const ctrl = new AbortController();
    const current = { owner, repo: repoName };
    (async () => {
      const secrets: CISecret[] = [];
      let pageToken: string | undefined;
      for (let i = 0; i < MAX_PAGES; i++) {
        const page = await listCISecrets(current, { pageSize: 100, pageToken, signal: ctrl.signal });
        secrets.push(...page.secrets);
        pageToken = page.next_page_token;
        if (!pageToken) break;
      }
      return secrets;
    })().then(
      (secrets) => {
        if (!ctrl.signal.aborted) setList({ status: "ok", secrets });
      },
      (err: unknown) => {
        if (!ctrl.signal.aborted) setList({ status: "error", message: listError(err) });
      },
    );
    return () => ctrl.abort();
  }, [owner, repoName, reload]);

  async function onSave(e: FormEvent) {
    e.preventDefault();
    if (!name || !value) return;
    setSaving(true);
    setFormMessage(null);
    try {
      const { secret, created } = await putCISecret(repo, name, value);
      setName("");
      setValue("");
      setFormMessage({ error: false, text: `${secret.name} ${created ? "added" : "updated"}.` });
      setReload((n) => n + 1);
    } catch (err) {
      setFormMessage({ error: true, text: formError(err) });
    } finally {
      setSaving(false);
    }
  }

  function onUpdate(secretName: string) {
    setName(secretName);
    setValue("");
    setFormMessage(null);
    valueRef.current?.focus();
  }

  async function onDelete(secretName: string) {
    setDeleting(true);
    try {
      await deleteCISecret(repo, secretName);
      setFormMessage({ error: false, text: `${secretName} deleted.` });
    } catch (err) {
      // Already gone is what the user wanted.
      if (!(err instanceof ApiError && err.status === 404)) {
        setFormMessage({ error: true, text: formError(err) });
      }
    } finally {
      setDeleting(false);
      setConfirming(null);
      setReload((n) => n + 1);
    }
  }

  return (
    <section className="dash-form dash-ci-secrets" aria-labelledby="ci-secrets-title">
      <h2 id="ci-secrets-title">CI secrets</h2>
      <p className="g2-muted">
        Every job of this repository gets these as environment variables, and their values are{" "}
        <code>[MASKED]</code> in job logs. A saved value cannot be shown again, only replaced.
      </p>

      {list.status === "loading" && <p className="g2-muted">Loading secrets…</p>}
      {list.status === "error" && (
        <p className="g2-error" role="alert">
          {list.message}
        </p>
      )}
      {list.status === "ok" &&
        (list.secrets.length === 0 ? (
          <p className="g2-muted">This repository has no CI secrets yet.</p>
        ) : (
          <ul className="dash-list" aria-label="CI secrets">
            {list.secrets.map((s) => (
              <li key={s.name} className="dash-list-row">
                {confirming === s.name ? (
                  <>
                    <span>
                      Delete <code>{s.name}</code>? Jobs that start afterwards no longer get it.
                    </span>
                    <span className="dash-form-actions">
                      <button
                        type="button"
                        className="g2-button dash-danger"
                        disabled={deleting}
                        onClick={() => onDelete(s.name)}
                      >
                        {deleting ? "Deleting…" : "Delete"}
                      </button>
                      <button type="button" className="g2-button" onClick={() => setConfirming(null)}>
                        Cancel
                      </button>
                    </span>
                  </>
                ) : (
                  <>
                    <div>
                      <code className="dash-secret-name">{s.name}</code>
                      <p className="g2-muted dash-hint">
                        Updated <time title={fullDate(s.updated_at)}>{timeAgo(s.updated_at)}</time>
                      </p>
                    </div>
                    <span className="dash-form-actions">
                      <button
                        type="button"
                        className="g2-button"
                        aria-label={`Update ${s.name}`}
                        onClick={() => onUpdate(s.name)}
                      >
                        Update
                      </button>
                      <button
                        type="button"
                        className="g2-button dash-danger"
                        aria-label={`Delete ${s.name}`}
                        onClick={() => setConfirming(s.name)}
                      >
                        Delete
                      </button>
                    </span>
                  </>
                )}
              </li>
            ))}
          </ul>
        ))}

      <form className="dash-form" onSubmit={onSave} noValidate aria-label="Add or update a CI secret">
        {formMessage && (
          <p className={formMessage.error ? "g2-error" : "g2-notice"} role={formMessage.error ? "alert" : "status"}>
            {formMessage.text}
          </p>
        )}
        <div className="dash-field">
          <label htmlFor="secret-name">Name</label>
          <input
            id="secret-name"
            autoComplete="off"
            spellCheck={false}
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value.toUpperCase())}
            aria-describedby="secret-name-hint"
          />
          <p id="secret-name-hint" className="g2-muted dash-hint">
            Letters A–Z, digits and _, not starting with a digit, <code>CI_</code> or <code>GIT2_</code>. Saving an
            existing name replaces its value.
          </p>
        </div>
        <div className="dash-field">
          <label htmlFor="secret-value">Value</label>
          <textarea
            id="secret-value"
            ref={valueRef}
            rows={4}
            autoComplete="off"
            spellCheck={false}
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        </div>
        <div className="dash-form-actions">
          <button type="submit" className="g2-button g2-primary" disabled={!name || !value || saving}>
            {saving ? "Saving…" : "Save secret"}
          </button>
        </div>
      </form>
    </section>
  );
}

function listError(err: unknown): string {
  if (err instanceof ApiError && err.status === 503) {
    return "CI secrets are unavailable: this instance has no CI, or its CI service cannot be reached right now.";
  }
  return formError(err);
}
