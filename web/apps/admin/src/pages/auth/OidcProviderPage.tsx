import {
  ApiError,
  deleteOidcProvider,
  getOidcProvider,
  updateOidcProvider,
  type OidcProvider,
  type UpdateOidcProviderRequest,
} from "@git2/api";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { ErrorView, Loading } from "../../components/Status";
import { fullDate, timeAgo } from "../../lib/format";
import { CopyField, oidcErrorText, providerNotFound } from "./oidc";

// OidcProviderPage shows one OIDC provider (FR-21, UC-05): the redirect URI
// to register at the provider, its settings, enabling or disabling it
// (UC-05 A2), and deleting it.
export function OidcProviderPage() {
  const { id = "" } = useParams();
  const created = (useLocation().state as { created?: boolean } | null)?.created === true;
  const [provider, setProvider] = useState<OidcProvider | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [reload, setReload] = useState(0);
  const refresh = useCallback(() => setReload((n) => n + 1), []);

  useEffect(() => {
    const ctrl = new AbortController();
    setLoadError(null);
    getOidcProvider(id, ctrl.signal).then(setProvider, (err: unknown) => {
      if (!ctrl.signal.aborted) setLoadError(err);
    });
    return () => ctrl.abort();
  }, [id, reload]);

  // save sends one change; after a fault the provider is read again, since
  // the change may have been saved.
  async function save(change: UpdateOidcProviderRequest): Promise<string | null> {
    try {
      setProvider(await updateOidcProvider(id, change));
      return null;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status === 0 || err.status >= 500) refresh();
      return oidcErrorText(err);
    }
  }

  const p = provider && provider.id === id ? provider : null;

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/authentication">Authentication</Link>
        </p>
        {p ? (
          <>
            <h1>
              {p.display_name}{" "}
              <span className={p.enabled ? "admin-status" : "admin-status admin-status-off"}>
                {p.enabled ? "Enabled" : "Disabled"}
              </span>
            </h1>
            <p className="g2-muted">
              {p.slug} · added <span title={fullDate(p.created_at)}>{timeAgo(p.created_at)}</span> ·{" "}
              <Link to={`/audit-log?object_type=oidc_provider&object_id=${encodeURIComponent(p.id)}`}>Changes</Link>
            </p>
          </>
        ) : (
          <h1>OIDC provider</h1>
        )}
      </header>

      {created && p && (
        <p className="g2-notice" role="status">
          Provider added. Register the redirect URI below at the provider before anyone signs in with it.
        </p>
      )}
      {loadError !== null && <ErrorView error={loadError} notFound={providerNotFound} />}
      {!provider && loadError === null && <Loading />}
      {p && (
        <>
          <section className="admin-card">
            <h2>At the provider</h2>
            {p.redirect_uri ? (
              <>
                <CopyField id="oidc-redirect-uri" label="Redirect URI" value={p.redirect_uri} />
                <p className="g2-muted admin-hint">
                  Register exactly this as the client&rsquo;s redirect (callback) URI. It comes from GIT2_EXTERNAL_URL and the
                  short name.
                </p>
              </>
            ) : (
              <p className="g2-muted">
                The redirect URI needs GIT2_EXTERNAL_URL, which the operator sets in git2.yaml.
              </p>
            )}
          </section>
          {/* The key resets the form when the saved provider changes under it. */}
          <ProviderForm key={`${p.display_name}|${p.issuer}|${p.client_id}|${p.updated_at}`} provider={p} save={save} />
          <EnableForm provider={p} save={save} />
          <DeleteProvider provider={p} />
        </>
      )}
    </section>
  );
}

function ProviderForm({
  provider: p,
  save,
}: {
  provider: OidcProvider;
  save: (c: UpdateOidcProviderRequest) => Promise<string | null>;
}) {
  const [displayName, setDisplayName] = useState(p.display_name);
  const [issuer, setIssuer] = useState(p.issuer);
  const [clientId, setClientId] = useState(p.client_id);
  const [secret, setSecret] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const change: UpdateOidcProviderRequest = {};
  if (displayName.trim() !== p.display_name) change.display_name = displayName.trim();
  if (issuer.trim() !== p.issuer) change.issuer = issuer.trim();
  if (clientId.trim() !== p.client_id) change.client_id = clientId.trim();
  if (secret !== "") change.client_secret = secret;
  const dirty = Object.keys(change).length > 0;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!dirty) return;
    setSaving(true);
    setError(null);
    const err = await save(change);
    // On success the page remounts this form with the saved values.
    if (err) {
      setError(err);
      setSaving(false);
    }
  }

  return (
    <form className="admin-card admin-form" onSubmit={onSubmit} noValidate>
      <h2>Settings</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-field">
        <label htmlFor="oidc-display-name">Button name</label>
        <input id="oidc-display-name" maxLength={100} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
      </div>
      <div className="admin-field">
        <label htmlFor="oidc-issuer">Issuer URL</label>
        <input id="oidc-issuer" type="url" spellCheck={false} value={issuer} onChange={(e) => setIssuer(e.target.value)} />
      </div>
      <div className="admin-field">
        <label htmlFor="oidc-client-id">Client ID</label>
        <input id="oidc-client-id" spellCheck={false} value={clientId} onChange={(e) => setClientId(e.target.value)} />
        <p className="g2-muted admin-hint">
          The issuer and the client ID cannot change while accounts are linked to this provider; add a new provider
          instead.
        </p>
      </div>
      <div className="admin-field">
        <label htmlFor="oidc-client-secret">New client secret</label>
        <input
          id="oidc-client-secret"
          type="password"
          autoComplete="new-password"
          placeholder={p.has_client_secret ? "Leave empty to keep the stored one" : "Not set"}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
      </div>
      <div className="admin-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!dirty || saving}>
          {saving ? "Saving…" : "Save changes"}
        </button>
      </div>
    </form>
  );
}

// EnableForm turns the provider on or off (UC-05 A2): off, it leaves the
// sign-in pages and its sign-ins are refused; accounts stay.
function EnableForm({
  provider: p,
  save,
}: {
  provider: OidcProvider;
  save: (c: UpdateOidcProviderRequest) => Promise<string | null>;
}) {
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function toggle() {
    setSaving(true);
    setError(null);
    const err = await save({ enabled: !p.enabled });
    setError(err);
    setSaving(false);
  }

  return (
    <section className="admin-card admin-form">
      <h2>{p.enabled ? "Disable" : "Enable"}</h2>
      <p>
        {p.enabled
          ? "Disabled, the provider leaves the sign-in pages and its sign-ins are refused. Accounts made through it stay."
          : "Enabled, the provider is a button on the sign-in pages again."}
      </p>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-form-actions">
        <button type="button" className="g2-button" disabled={saving} onClick={() => void toggle()}>
          {saving ? "Saving…" : p.enabled ? "Disable provider" : "Enable provider"}
        </button>
      </div>
    </section>
  );
}

function DeleteProvider({ provider: p }: { provider: OidcProvider }) {
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);

  async function remove() {
    setDeleting(true);
    setError(null);
    try {
      await deleteOidcProvider(p.id);
      navigate("/authentication", { replace: true });
    } catch (err) {
      setError(oidcErrorText(err));
      setDeleting(false);
    }
  }

  return (
    <section className="admin-card admin-form admin-danger-zone">
      <h2>Delete provider</h2>
      <p>
        Accounts made through it stay, but lose their link to it: an account without a password can then sign in only
        another way, or not at all. To pause a provider, disable it instead.
      </p>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="admin-form-actions">
        {confirming ? (
          <>
            <button type="button" className="g2-button admin-danger" disabled={deleting} onClick={() => void remove()}>
              {deleting ? "Deleting…" : `Delete ${p.display_name}`}
            </button>
            <button type="button" className="g2-button" disabled={deleting} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </>
        ) : (
          <button type="button" className="g2-button admin-danger" onClick={() => setConfirming(true)}>
            Delete provider…
          </button>
        )}
      </div>
    </section>
  );
}
