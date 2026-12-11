import { ApiError, getSettings, updateInstanceSettings, type InstanceSettingsView } from "@git2/api";
import { useEffect, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { ErrorView, Loading } from "../components/Status";
import { errorText } from "../lib/errors";
import { fullDate, timeAgo } from "../lib/format";

const maxName = 100;

// SettingsPage is Admin → Settings (WBS-11.1, FR-65,
// docs/design/instance-settings-v0.md): what an admin changes at run time,
// and, read-only, what only the operator changes in git2.yaml. Every change
// is in the audit log.
export function SettingsPage() {
  const [settings, setSettings] = useState<InstanceSettingsView | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [reload, setReload] = useState(0);
  // Kept here, not in the form: a save remounts the form (its key is the
  // saved name), and the notice must outlive that.
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    getSettings(ctrl.signal).then(setSettings, (err: unknown) => {
      if (!ctrl.signal.aborted) setLoadError(err);
    });
    return () => ctrl.abort();
  }, [reload]);

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <h1>Settings</h1>
        <p className="g2-muted">
          Settings of this git2 instance. Every change is recorded in the <Link to="/audit-log?action=settings.">audit log</Link>.
        </p>
      </header>

      {loadError !== null && <ErrorView error={loadError} />}
      {!settings && loadError === null && <Loading />}
      {settings && (
        <>
          {/* The key resets the form when the saved name changes under it. */}
          <InstanceForm
            key={settings.instance.name}
            settings={settings}
            saved={saved}
            onEdit={() => setSaved(false)}
            onSaved={(next) => {
              setSettings(next);
              setSaved(true);
            }}
            onFault={() => setReload((n) => n + 1)}
          />

          <section className="admin-card">
            <h2>Address</h2>
            <p>
              <code className="admin-break">{settings.external_url}</code>
            </p>
            <p className="g2-muted">
              Clone URLs, sign-in redirects and links use this address. The operator sets it as{" "}
              <code>GIT2_EXTERNAL_URL</code> in <code>git2.yaml</code>; changing it takes a restart of git2.
            </p>
          </section>

          <section className="admin-card">
            <h2>Elsewhere</h2>
            <ul className="admin-plain-list admin-settings-elsewhere">
              <li>
                <strong>Sign-in providers</strong> (OIDC and LDAP): on the Authentication page.
              </li>
              <li>
                <strong>Runners</strong>: registration tokens and the runner list, on the Runners page.
              </li>
              <li>
                <strong>Backups</strong>: schedule and retention, next to the destination and key from{" "}
                <code>git2.yaml</code>, on the Backups page.
              </li>
            </ul>
            <p className="g2-muted">These pages are on their way.</p>
          </section>
        </>
      )}
    </section>
  );
}

function InstanceForm({
  settings,
  saved,
  onEdit,
  onSaved,
  onFault,
}: {
  settings: InstanceSettingsView;
  saved: boolean;
  onEdit: () => void;
  onSaved: (s: InstanceSettingsView) => void;
  onFault: () => void;
}) {
  const current = settings.instance;
  const [name, setName] = useState(current.name);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const trimmed = name.trim();
  const dirty = trimmed !== current.name;
  const tooLong = [...trimmed].length > maxName;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!dirty || trimmed === "" || tooLong) return;
    setSaving(true);
    setError(null);
    onEdit();
    try {
      const next = await updateInstanceSettings({ name: trimmed });
      setSaving(false);
      onSaved(next);
    } catch (err) {
      setError(errorText(err));
      setSaving(false);
      // A fault may have saved it anyway: read the settings again.
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) onFault();
    }
  }

  return (
    <form className="admin-card admin-form" onSubmit={onSubmit} noValidate>
      <h2>Instance</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      {saved && (
        <p className="g2-notice" role="status">
          Saved. The sign-in pages show the new name.
        </p>
      )}
      <div className="admin-field">
        <label htmlFor="settings-name">Name</label>
        <input
          id="settings-name"
          maxLength={maxName + 20}
          autoComplete="off"
          value={name}
          aria-describedby="settings-name-hint"
          aria-invalid={tooLong || undefined}
          onChange={(e) => {
            setName(e.target.value);
            onEdit();
          }}
        />
        <p id="settings-name-hint" className="g2-muted admin-hint">
          How this instance calls itself, for example &ldquo;Acme Git&rdquo;. Shown on the sign-in pages. 1 to {maxName}{" "}
          characters.
          {current.updated_at && (
            <>
              {" "}
              Last changed <span title={fullDate(current.updated_at)}>{timeAgo(current.updated_at)}</span>
              {current.updated_by && <> by {current.updated_by}</>}.
            </>
          )}
        </p>
      </div>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!dirty || trimmed === "" || tooLong || saving}>
          {saving ? "Saving…" : "Save"}
        </button>
      </div>
    </form>
  );
}
