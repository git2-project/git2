import { createOidcProvider } from "@git2/api";
import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import { oidcErrorText, slugPattern } from "./oidc";

// NewOidcProviderPage adds an OIDC provider (FR-21, UC-05). admin-api checks
// the issuer's discovery document before it saves anything, and says why a
// check failed. The provider's page then shows the redirect URI to register.
export function NewOidcProviderPage() {
  const navigate = useNavigate();
  const [slug, setSlug] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [issuer, setIssuer] = useState("");
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const complete = [slug, displayName, issuer, clientId, clientSecret].every((v) => v.trim() !== "");

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!slugPattern.test(slug.trim())) {
      setError("The short name must be 3 to 39 lowercase letters, digits, _ and -, starting with a letter or digit.");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const p = await createOidcProvider({
        slug: slug.trim(),
        display_name: displayName.trim(),
        issuer: issuer.trim(),
        client_id: clientId.trim(),
        client_secret: clientSecret,
        enabled,
      });
      navigate(`/authentication/oidc/${p.id}`, { replace: true, state: { created: true } });
    } catch (err) {
      setError(oidcErrorText(err));
      setSubmitting(false);
    }
  }

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/authentication">Authentication</Link>
        </p>
        <h1>Add an OIDC provider</h1>
        <p className="g2-muted">
          Create a client (an &ldquo;application&rdquo;) at the provider first. After saving, this page shows the redirect URI to
          register there.
        </p>
      </header>

      <form className="admin-form" onSubmit={onSubmit} noValidate>
        {error && (
          <p className="g2-error" role="alert">
            {error}
          </p>
        )}
        <div className="admin-field">
          <label htmlFor="oidc-display-name">Button name</label>
          <input id="oidc-display-name" maxLength={100} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          <p className="g2-muted admin-hint">Shown as &ldquo;Continue with …&rdquo; on the sign-in pages, for example &ldquo;Company SSO&rdquo;.</p>
        </div>
        <div className="admin-field">
          <label htmlFor="oidc-slug">Short name</label>
          <input
            id="oidc-slug"
            autoComplete="off"
            spellCheck={false}
            maxLength={39}
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
          />
          <p className="g2-muted admin-hint">
            Part of the redirect URI, so it cannot change later. 3 to 39 lowercase letters, digits, <code>_</code> and{" "}
            <code>-</code>.
          </p>
        </div>
        <div className="admin-field">
          <label htmlFor="oidc-issuer">Issuer URL</label>
          <input
            id="oidc-issuer"
            type="url"
            autoComplete="off"
            spellCheck={false}
            placeholder="https://login.example.com/realms/company"
            value={issuer}
            onChange={(e) => setIssuer(e.target.value)}
          />
          <p className="g2-muted admin-hint">
            An https URL; git2 reads <code>/.well-known/openid-configuration</code> under it before saving.
          </p>
        </div>
        <div className="admin-field">
          <label htmlFor="oidc-client-id">Client ID</label>
          <input id="oidc-client-id" autoComplete="off" spellCheck={false} value={clientId} onChange={(e) => setClientId(e.target.value)} />
        </div>
        <div className="admin-field">
          <label htmlFor="oidc-client-secret">Client secret</label>
          <input
            id="oidc-client-secret"
            type="password"
            autoComplete="new-password"
            value={clientSecret}
            onChange={(e) => setClientSecret(e.target.value)}
          />
          <p className="g2-muted admin-hint">Stored encrypted, and never shown again.</p>
        </div>
        <label className="admin-check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> Show it on the sign-in
          pages now
        </label>
        <div className="admin-form-actions">
          <button type="submit" className="g2-button g2-primary" disabled={submitting || !complete}>
            {submitting ? "Checking the issuer…" : "Add provider"}
          </button>
        </div>
      </form>
    </section>
  );
}
