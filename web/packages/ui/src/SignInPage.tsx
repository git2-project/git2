import { listSignInProviders, oidcStartUrl, type SignInProvider } from "@git2/api";
import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useHref, useLocation, useNavigate, useSearchParams, type Location } from "react-router-dom";
import { AuthLayout, type AuthIntro, type OtherPlane } from "./AuthLayout";
import { useAuth } from "./AuthProvider";
import { Field, PasswordField } from "./Field";
import { LockIcon, MailIcon } from "./icons";
import { authErrorMessage, ssoErrorMessage } from "./messages";
import type { RegisteredState } from "./RegisterPage";

interface SignInPageProps {
  // Shown in the heading: "Sign in to git2 Dash".
  plane: string;
  intro: AuthIntro;
  otherPlane?: OtherPlane;
  // Route of the registration page, if this app has one (development only).
  registerPath?: string;
}

export function SignInPage({ plane, intro, otherPlane, registerPath }: SignInPageProps) {
  const { status, sessionExpired, signIn } = useAuth();
  const navigate = useNavigate();
  const location = useLocation();
  const state = location.state as ({ from?: Location } & Partial<RegisteredState>) | null;
  const from = state?.from?.pathname ?? "/";
  const registeredEmail = state?.registeredEmail;
  // A sign-in through a provider comes back here with ?sso_error=<reason>.
  const [searchParams] = useSearchParams();
  const ssoError = searchParams.get("sso_error");
  // The full path to come back to after a provider, with Admin's /admin
  // prefix: auth-svc picks the plane's callback page from it.
  const returnTo = useHref({
    pathname: from,
    search: state?.from?.search ?? "",
    hash: state?.from?.hash ?? "",
  });
  const providers = useSignInProviders();

  const [email, setEmail] = useState(registeredEmail ?? "");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (status === "signed-in" && !submitting) {
    return <Navigate to={from} replace />;
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      await signIn(email, password);
      navigate(from, { replace: true });
    } catch (err) {
      setError(authErrorMessage(err));
      setSubmitting(false);
    }
  }

  return (
    <AuthLayout
      plane={plane}
      otherPlane={otherPlane}
      intro={intro}
      tabs={registerPath ? { signInPath: location.pathname, registerPath } : undefined}
      title={`Sign in to git2 ${plane}`}
      subtitle="Sign in with the account your administrator gave you."
      footer={
        registerPath && (
          <>
            No account yet? <Link to={registerPath}>Create one</Link>
          </>
        )
      }
    >
      <form className="g2-form" onSubmit={onSubmit} noValidate>
        {registeredEmail && !error && (
          <p className="g2-notice" role="status">
            Your account was created. Sign in to continue.
          </p>
        )}
        {ssoError && !error && (
          <p className="g2-error" role="alert">
            {ssoErrorMessage(ssoError)}
          </p>
        )}
        {sessionExpired && !registeredEmail && !error && !ssoError && (
          <p className="g2-notice" role="status">
            Your session has expired. Sign in again to continue.
          </p>
        )}
        {error && (
          <p className="g2-error" role="alert">
            {error}
          </p>
        )}
        {providers.length > 0 && (
          <>
            <div className="g2-sso">
              {providers.map((p) => (
                <a key={p.slug} className="g2-button g2-block g2-sso-button" href={oidcStartUrl(p.slug, returnTo)}>
                  Continue with {p.display_name}
                </a>
              ))}
            </div>
            <p className="g2-divider">or sign in with your password</p>
          </>
        )}
        <Field
          label="Email"
          icon={<MailIcon />}
          type="email"
          autoComplete="username"
          placeholder="you@example.com"
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
        <PasswordField
          label="Password"
          icon={<LockIcon />}
          autoComplete="current-password"
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <button type="submit" className="g2-button g2-primary g2-block" disabled={submitting || !email || !password}>
          {submitting ? "Signing in…" : "Sign in"}
        </button>
      </form>
    </AuthLayout>
  );
}

// useSignInProviders lists the enabled OIDC providers. While it loads, and
// when it fails, the list is empty: password sign-in works without it.
function useSignInProviders(): SignInProvider[] {
  const [providers, setProviders] = useState<SignInProvider[]>([]);
  useEffect(() => {
    const ctrl = new AbortController();
    listSignInProviders(ctrl.signal).then(setProviders, () => {
      // Unavailable or not set up: no buttons.
    });
    return () => ctrl.abort();
  }, []);
  return providers;
}
