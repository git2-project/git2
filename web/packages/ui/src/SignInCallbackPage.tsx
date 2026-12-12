import { ApiError } from "@git2/api";
import { useEffect, useRef } from "react";
import { useHref, useNavigate } from "react-router-dom";
import { useAuth } from "./AuthProvider";

// SignInCallbackPage is /sign-in/callback (Admin: /admin/sign-in/callback),
// where auth-svc sends the browser back from a provider with a one-time code
// (docs/design/oidc-v0.md). It takes the code out of the address bar first,
// so it stays out of history and Referer headers, trades it for a session and
// goes to the path the answer names. It never navigates to a place read from
// its own URL.
export function SignInCallbackPage() {
  const { signInWithCode } = useAuth();
  const navigate = useNavigate();
  // The router's root as a full path: "/" for Dash, "/admin" for Admin.
  const base = useHref("/");
  // The code works once. StrictMode runs effects twice in development, and
  // the second run would find the address bar already cleaned.
  const started = useRef(false);

  useEffect(() => {
    if (started.current) return;
    started.current = true;

    const code = new URLSearchParams(window.location.search).get("code");
    window.history.replaceState(window.history.state, "", window.location.pathname);
    if (!code) {
      navigate("/sign-in?sso_error=failed", { replace: true });
      return;
    }
    signInWithCode(code).then(
      (returnTo) => {
        const inApp = pathInApp(base, returnTo);
        if (inApp !== null) navigate(inApp, { replace: true });
        // A path of the other plane: a full page load.
        else window.location.replace(returnTo);
      },
      (err: unknown) => {
        // 401: used, older than 60 seconds or from another browser. Anything
        // else is a fault on our side; the code may be spent either way.
        const reason = err instanceof ApiError && err.status === 401 ? "expired" : "failed";
        navigate(`/sign-in?sso_error=${reason}`, { replace: true });
      },
    );
  }, [base, navigate, signInWithCode]);

  return (
    <p className="g2-center g2-muted" role="status">
      Signing you in…
    </p>
  );
}

// pathInApp turns a full path into one for this app's router, or null when it
// belongs elsewhere. base is the router's root as useHref("/") gives it.
export function pathInApp(base: string, path: string): string | null {
  const root = base.replace(/\/+$/, "");
  if (root === "") return path;
  if (path === root) return "/";
  if (!path.startsWith(root)) return null;
  const rest = path.slice(root.length);
  if (rest.startsWith("/")) return rest;
  if (rest.startsWith("?") || rest.startsWith("#")) return `/${rest}`;
  // "/administrator" is not under "/admin".
  return null;
}
