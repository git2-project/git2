import { getLdapSettings, listOidcProviders, type LdapSettings, type OidcProvider } from "@git2/api";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ErrorView, Loading } from "../../components/Status";

// AuthenticationPage is Admin → Authentication (WBS-4.1, FR-21, UC-05): the
// ways people sign in besides their git2 password: OIDC providers and the
// LDAP directory.
export function AuthenticationPage() {
  const [providers, setProviders] = useState<OidcProvider[] | null>(null);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    const ctrl = new AbortController();
    listOidcProviders(ctrl.signal).then(setProviders, (err: unknown) => {
      if (!ctrl.signal.aborted) setError(err);
    });
    return () => ctrl.abort();
  }, []);

  return (
    <section className="admin-page">
      <header className="admin-page-header">
        <h1>Authentication</h1>
        <p className="g2-muted">
          Ways to sign in besides a git2 password. Password sign-in keeps working when a provider is down.
        </p>
      </header>

      <section className="admin-card">
        <div className="admin-card-header">
          <h2>OIDC providers</h2>
          <Link to="/authentication/oidc/new" className="g2-button g2-primary">
            Add provider
          </Link>
        </div>
        <p className="g2-muted">
          Each enabled provider is a &ldquo;Continue with …&rdquo; button on the sign-in pages. A first sign-in creates an
          account, or links one whose email the provider has verified. <strong>Add only providers that verify email
          addresses.</strong>
        </p>
        {error !== null && <ErrorView error={error} />}
        {!providers && error === null && <Loading />}
        {providers && providers.length === 0 && <p className="g2-muted">No providers yet.</p>}
        {providers && providers.length > 0 && (
          <table className="admin-table">
            <thead>
              <tr>
                <th scope="col">Provider</th>
                <th scope="col">Issuer</th>
                <th scope="col">Status</th>
              </tr>
            </thead>
            <tbody>
              {providers.map((p) => (
                <tr key={p.id}>
                  <td>
                    <Link to={`/authentication/oidc/${p.id}`} className="admin-strong-link">
                      {p.display_name}
                    </Link>{" "}
                    <span className="g2-muted">({p.slug})</span>
                  </td>
                  <td className="admin-break g2-muted">{p.issuer}</td>
                  <td>
                    <span className={p.enabled ? "admin-status" : "admin-status admin-status-off"}>
                      {p.enabled ? "Enabled" : "Disabled"}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <LdapCard />
    </section>
  );
}

// LdapCard says whether LDAP is set up and on, and leads to its page.
function LdapCard() {
  // undefined while loading, null when LDAP is not configured.
  const [settings, setSettings] = useState<LdapSettings | null | undefined>(undefined);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    const ctrl = new AbortController();
    getLdapSettings(ctrl.signal).then(setSettings, (err: unknown) => {
      if (!ctrl.signal.aborted) setError(err);
    });
    return () => ctrl.abort();
  }, []);

  return (
    <section className="admin-card">
      <div className="admin-card-header">
        <h2>LDAP</h2>
        <Link to="/authentication/ldap" className={settings === null ? "g2-button g2-primary" : "g2-button"}>
          {settings === null ? "Set up LDAP" : "LDAP settings"}
        </Link>
      </div>
      <p className="g2-muted">
        Sign-in with a directory username and password, and team memberships from directory groups.
      </p>
      {error !== null && <ErrorView error={error} />}
      {settings === undefined && error === null && <Loading />}
      {settings === null && <p className="g2-muted">Not set up.</p>}
      {settings && (
        <p>
          <span className={settings.enabled ? "admin-status" : "admin-status admin-status-off"}>
            {settings.enabled ? "Enabled" : "Disabled"}
          </span>{" "}
          <span className="admin-break g2-muted">{settings.url}</span>
        </p>
      )}
    </section>
  );
}
