import { createTeam } from "@git2/api";
import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import { errorText } from "../lib/errors";

// The team-name rule of admin-api (the same as usernames): checked here only
// to say so early; the server decides.
const namePattern = /^[a-z0-9][a-z0-9_-]{2,38}$/;
export const maxDescription = 500;

// NewTeamPage creates a team (FR-15) and opens it, to add members.
export function NewTeamPage() {
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const trimmed = name.trim();
  const nameOK = namePattern.test(trimmed);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!nameOK) {
      setError("The name must be 3 to 39 lowercase letters, digits, _ and -, starting with a letter or digit.");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const team = await createTeam({ name: trimmed, description: description.trim() });
      navigate(`/teams/${team.id}`, { replace: true, state: { created: true } });
    } catch (err) {
      setError(errorText(err));
      setSubmitting(false);
    }
  }

  return (
    <section className="admin-page admin-narrow">
      <header className="admin-page-header">
        <p className="admin-crumb">
          <Link to="/teams">Teams</Link>
        </p>
        <h1>New team</h1>
      </header>

      <form className="admin-form" onSubmit={onSubmit} noValidate>
        {error && (
          <p className="g2-error" role="alert">
            {error}
          </p>
        )}
        <div className="admin-field">
          <label htmlFor="team-name">Name</label>
          <input
            id="team-name"
            autoComplete="off"
            spellCheck={false}
            maxLength={39}
            aria-describedby="team-name-hint"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <p id="team-name-hint" className="g2-muted admin-hint">
            3 to 39 lowercase letters, digits, <code>_</code> and <code>-</code>, starting with a letter or digit. It can be
            changed later.
          </p>
        </div>
        <div className="admin-field">
          <label htmlFor="team-description">Description</label>
          <textarea
            id="team-description"
            rows={3}
            maxLength={maxDescription}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
        <div className="admin-form-actions">
          <button type="submit" className="g2-button g2-primary" disabled={submitting || trimmed === ""}>
            {submitting ? "Creating…" : "Create team"}
          </button>
        </div>
      </form>
    </section>
  );
}
