import { createUser, type InstanceRole } from "@git2/api";
import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import { errorText } from "../lib/errors";

// NewUserPage creates an account with an initial password (WBS-3.1, FR-08).
// admin-api checks every field; its 400 and 409 messages are shown as they
// come.
export function NewUserPage() {
  const navigate = useNavigate();
  const [email, setEmail] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [role, setRole] = useState<InstanceRole>("user");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const complete = email.trim() !== "" && username.trim() !== "" && password !== "";

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!complete) return;
    setSubmitting(true);
    setError(null);
    try {
      const user = await createUser({ email: email.trim(), username: username.trim(), password, role });
      navigate(`/users/${user.id}`, { state: { created: true } });
    } catch (err) {
      setError(errorText(err));
      setSubmitting(false);
    }
  }

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/users">Users</Link>
        </p>
        <h1>New user</h1>
      </header>

      <form className="admin-form" onSubmit={onSubmit} noValidate>
        {error && (
          <p className="g2-error" role="alert">
            {error}
          </p>
        )}
        <div className="admin-field">
          <label htmlFor="user-email">Email</label>
          <input
            id="user-email"
            type="email"
            autoComplete="off"
            spellCheck={false}
            maxLength={254}
            required
            autoFocus
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </div>
        <div className="admin-field">
          <label htmlFor="user-username">Username</label>
          <input
            id="user-username"
            aria-describedby="user-username-hint"
            autoComplete="off"
            spellCheck={false}
            maxLength={39}
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
          <p id="user-username-hint" className="g2-muted admin-hint">
            3 to 39 lowercase letters, digits, <code>_</code> and <code>-</code>, starting with a letter or digit. It
            appears in repository URLs and cannot be changed later.
          </p>
        </div>
        <div className="admin-field">
          <label htmlFor="user-password">Initial password</label>
          <div className="admin-input-row">
            <input
              id="user-password"
              type={showPassword ? "text" : "password"}
              aria-describedby="user-password-hint"
              autoComplete="new-password"
              maxLength={72}
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            <button
              type="button"
              className="g2-button"
              aria-pressed={showPassword}
              onClick={() => setShowPassword((v) => !v)}
            >
              {showPassword ? "Hide" : "Show"}
            </button>
          </div>
          <p id="user-password-hint" className="g2-muted admin-hint">
            8 to 72 characters. Give it to the user over a channel you trust.
          </p>
        </div>
        <fieldset className="admin-field admin-choice">
          <legend>Role</legend>
          <label>
            <input type="radio" name="role" checked={role === "user"} onChange={() => setRole("user")} />
            <span>
              <strong>User</strong>
              <span className="g2-muted"> · works with repositories in Dash</span>
            </span>
          </label>
          <label>
            <input type="radio" name="role" checked={role === "admin"} onChange={() => setRole("admin")} />
            <span>
              <strong>Admin</strong>
              <span className="g2-muted"> · also manages this instance in Admin</span>
            </span>
          </label>
        </fieldset>
        <div className="admin-form-actions">
          <button type="submit" className="g2-button g2-primary" disabled={submitting || !complete}>
            {submitting ? "Creating…" : "Create user"}
          </button>
          <Link to="/users" className="g2-button">
            Cancel
          </Link>
        </div>
      </form>
    </section>
  );
}
