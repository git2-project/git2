import { ApiError, createFirstAdmin, getSetupStatus } from "@git2/api";
import { AuthLayout, Field, LockIcon, MailIcon, PasswordField, ShieldIcon, UserIcon, useAuth } from "@git2/ui";
import { useEffect, useState, type FormEvent } from "react";
import { Navigate, useNavigate } from "react-router-dom";
import { adminIntro } from "../intro";

// The same limits as auth-svc: bcrypt ignores everything past 72 bytes.
const MIN_PASSWORD = 8;
const MAX_PASSWORD_BYTES = 72;

type Status = "loading" | "needed" | "done" | "error";

// SetupPage is /admin/setup, the setup wizard (FR-64, WBS-11.1): on a fresh
// install it creates the first admin with the one-time setup token from the
// server log (docs/design/identity-v0.md, "The first admin"), signs them in
// and opens Admin. Once an admin exists, the page is gone: it shows sign-in.
export function SetupPage() {
  const [status, setStatus] = useState<Status>("loading");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const ctrl = new AbortController();
    setStatus("loading");
    getSetupStatus(ctrl.signal).then(
      ({ needsSetup }) => setStatus(needsSetup ? "needed" : "done"),
      () => {
        if (!ctrl.signal.aborted) setStatus("error");
      },
    );
    return () => ctrl.abort();
  }, [attempt]);

  if (status === "done") return <Navigate to="/sign-in" replace />;

  return (
    <AuthLayout
      plane="Admin"
      intro={adminIntro}
      title="Set up git2"
      subtitle="Create the first administrator. They can then add users, teams and sign-in providers in Admin."
    >
      {status === "loading" && (
        <p className="g2-muted" role="status">
          Checking whether git2 is set up…
        </p>
      )}
      {status === "error" && (
        <div className="g2-form">
          <p className="g2-error" role="alert">
            git2 could not tell whether setup is needed. Check that it is running, then try again.
          </p>
          <button type="button" className="g2-button g2-block" onClick={() => setAttempt((n) => n + 1)}>
            Try again
          </button>
        </div>
      )}
      {status === "needed" && <SetupForm />}
    </AuthLayout>
  );
}

function SetupForm() {
  const { signIn } = useAuth();
  const navigate = useNavigate();
  const [token, setToken] = useState("");
  const [email, setEmail] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const problem = passwordProblem(password);
    if (problem) {
      setError(problem);
      return;
    }
    setError(null);
    setSubmitting(true);
    try {
      await createFirstAdmin({ setupToken: token.trim(), email: email.trim(), username: username.trim(), password });
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && (await setupDone())) {
        // Someone finished setup meanwhile: the wizard is gone. Other 409s
        // ("username already taken") are shown below like a 400 (#98 review).
        navigate("/sign-in", { replace: true });
        return;
      }
      setError(setupErrorText(err));
      setSubmitting(false);
      return;
    }
    try {
      await signIn(email.trim(), password);
      navigate("/users", { replace: true });
    } catch {
      // The admin exists; signing in by hand is what is left. The sign-in
      // page says the account was created and fills in the email.
      navigate("/sign-in", { replace: true, state: { registeredEmail: email.trim() } });
    }
  }

  const complete = token.trim() !== "" && email.trim() !== "" && username.trim() !== "" && password !== "";

  return (
    <form className="g2-form" onSubmit={onSubmit} noValidate>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <PasswordField
        label="Setup token"
        icon={<ShieldIcon />}
        // Not "off": browsers ignore it on password inputs and may offer to
        // save the token as a password. A one-time code is what it is.
        autoComplete="one-time-code"
        spellCheck={false}
        hint="git2 printed it in its log when it started (setup_token), or it is the GIT2_SETUP_TOKEN you set. It works once, for one hour."
        required
        value={token}
        onChange={(e) => setToken(e.target.value)}
      />
      <Field
        label="Email"
        icon={<MailIcon />}
        type="email"
        autoComplete="email"
        placeholder="admin@example.com"
        required
        value={email}
        onChange={(e) => setEmail(e.target.value)}
      />
      <Field
        label="Username"
        icon={<UserIcon />}
        autoComplete="username"
        spellCheck={false}
        hint="3 to 39 lowercase letters, digits, _ and -. It cannot be changed later."
        required
        value={username}
        onChange={(e) => setUsername(e.target.value)}
      />
      <PasswordField
        label="Password"
        icon={<LockIcon />}
        autoComplete="new-password"
        hint={`${MIN_PASSWORD}–${MAX_PASSWORD_BYTES} characters.`}
        required
        value={password}
        onChange={(e) => setPassword(e.target.value)}
      />
      <button type="submit" className="g2-button g2-primary g2-block" disabled={submitting || !complete}>
        {submitting ? "Creating the administrator…" : "Create administrator"}
      </button>
    </form>
  );
}

// setupDone asks the status again: a 409 means "done" only when no setup is
// needed any more. Unreadable reads as not done, so the message shows.
async function setupDone(): Promise<boolean> {
  try {
    return !(await getSetupStatus()).needsSetup;
  } catch {
    return false;
  }
}

function passwordProblem(password: string): string | null {
  if (password.length < MIN_PASSWORD) return `Password must be at least ${MIN_PASSWORD} characters.`;
  if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) {
    return `Password must be at most ${MAX_PASSWORD_BYTES} bytes.`;
  }
  return null;
}

// setupErrorText: auth-svc writes the 400 and 403 messages for the
// operator ("invalid setup token", "setup token expired; restart git2 to get
// a new one"), so they are shown as they come.
function setupErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 400 || err.status === 403 || err.status === 409) return sentence(err.message);
    if (err.status === 429) return "Too many tries. Wait a minute, then try again.";
    if (err.status === 0) return "git2 could not be reached. Check that it is running, then try again.";
  }
  return "Something went wrong on the server. Try again in a moment.";
}

function sentence(s: string): string {
  const t = s.trim();
  if (!t) return "The request was refused.";
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? "" : ".");
}
