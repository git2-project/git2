import {
  createPersonalAccessToken,
  listPersonalAccessTokens,
  revokePersonalAccessToken,
  type CreatedPersonalAccessToken,
  type PersonalAccessToken,
  type TokenScope,
} from "@git2/api";
import { useAuth } from "@git2/ui";
import { useState, type FormEvent } from "react";
import { ConfirmDelete } from "../../components/ConfirmDelete";
import { CopyButton } from "../../components/CopyButton";
import { Await } from "../../components/Status";
import { formError } from "../../lib/errors";
import { fullDate, timeAgo } from "../../lib/format";
import { useItems } from "./useItems";

const gone = "This token no longer exists. Reload the page.";

// TokensPage is /settings/tokens: the caller's personal access tokens
// (FR-17, FR-18; docs/design/pat-v0.md). A new token's value is shown once,
// right after it is made, and kept only in this page's memory.
export function TokensPage() {
  const { user } = useAuth();
  const { state, add, remove } = useItems(listPersonalAccessTokens);
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<CreatedPersonalAccessToken | null>(null);

  return (
    <div className="dash-page">
      <div className="dash-page-header-row">
        <p className="g2-muted dash-settings-intro">
          Tokens let Git over HTTPS, the git2 CLI and scripts act as you. For Git, give your git2 username
          {user && (
            <>
              {" "}
              <strong>{user.username}</strong>
            </>
          )}{" "}
          and a token as the password.
        </p>
        {!creating && (
          <button
            type="button"
            className="g2-button g2-primary"
            onClick={() => {
              setCreated(null);
              setCreating(true);
            }}
          >
            New token
          </button>
        )}
      </div>

      {created && <NewTokenValue created={created} username={user?.username} onDone={() => setCreated(null)} />}

      {creating && (
        <NewTokenForm
          onCreated={(c) => {
            add(c.token);
            setCreated(c);
            setCreating(false);
          }}
          onCancel={() => setCreating(false)}
        />
      )}

      <Await state={state}>
        {(tokens) =>
          tokens.length === 0 ? (
            <p className="dash-box dash-box-message g2-muted">You have no access tokens.</p>
          ) : (
            <ul className="dash-list" aria-label="Access tokens">
              {tokens.map((t) => (
                <TokenRow
                  key={t.id}
                  token={t}
                  onRevoke={async () => {
                    await revokePersonalAccessToken(t.id);
                    remove(t.id);
                    if (created?.token.id === t.id) setCreated(null);
                  }}
                />
              ))}
            </ul>
          )
        }
      </Await>
    </div>
  );
}

function TokenRow({ token, onRevoke }: { token: PersonalAccessToken; onRevoke: () => Promise<void> }) {
  const expired = token.expires_at !== null && new Date(token.expires_at).getTime() <= Date.now();
  return (
    <li className="dash-list-row">
      <div className="dash-item">
        <p>
          <strong>{token.name}</strong>
          <span className="dash-badge">{scopeLabel(token.scopes)}</span>
          {expired && <span className="dash-badge dash-badge-danger">Expired</span>}
        </p>
        <p className="g2-muted dash-item-meta">
          <code className="dash-sha">{token.token_prefix}…</code>
          <span title={fullDate(token.created_at)}>Created {timeAgo(token.created_at)}</span>
          <span title={token.last_used_at ? fullDate(token.last_used_at) : undefined}>
            {token.last_used_at ? `Last used ${timeAgo(token.last_used_at)}` : "Never used"}
          </span>
          <span title={token.expires_at ? fullDate(token.expires_at) : undefined}>
            {token.expires_at === null
              ? "No expiry"
              : `${expired ? "Expired" : "Expires"} ${timeAgo(token.expires_at)}`}
          </span>
        </p>
      </div>
      <ConfirmDelete
        action="Revoke"
        name={token.name}
        question="Anything that uses this token stops working at once."
        onConfirm={onRevoke}
        errorText={(err) => formError(err, gone)}
      />
    </li>
  );
}

// scopeLabel: "write" includes "read", and auth-svc stores ["write"] as
// ["read", "write"].
function scopeLabel(scopes: TokenScope[]): string {
  return scopes.includes("write") ? "Read and write" : "Read only";
}

function NewTokenValue({
  created,
  username,
  onDone,
}: {
  created: CreatedPersonalAccessToken;
  username?: string;
  onDone: () => void;
}) {
  return (
    <div className="dash-box dash-new-secret" role="status">
      <div className="dash-box-header">
        <strong>Token “{created.token.name}” created</strong>
      </div>
      <div className="dash-new-secret-body">
        <p>Copy it now. git2 keeps only a hash, so it cannot show this token again.</p>
        <div className="dash-clone">
          <code aria-label="New token">{created.value}</code>
          <CopyButton text={created.value} />
        </div>
        {username && (
          <p className="g2-muted dash-hint">
            When Git asks, the username is <strong>{username}</strong> and the password is this token.
          </p>
        )}
        <div className="dash-form-actions">
          <button type="button" className="g2-button" onClick={onDone}>
            Done
          </button>
        </div>
      </div>
    </div>
  );
}

const expiryChoices = [
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
  { value: "365", label: "1 year" },
  { value: "custom", label: "On a date…" },
  { value: "never", label: "No expiry" },
] as const;

type Expiry = (typeof expiryChoices)[number]["value"];

function NewTokenForm({
  onCreated,
  onCancel,
}: {
  onCreated: (c: CreatedPersonalAccessToken) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState("");
  const [scope, setScope] = useState<TokenScope>("read");
  const [expiry, setExpiry] = useState<Expiry>("30");
  const [date, setDate] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const ready = name.trim() !== "" && (expiry !== "custom" || date !== "");

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!ready) return;
    setSubmitting(true);
    setError(null);
    try {
      const expiresAt = expiresAtFor(expiry, date);
      onCreated(
        await createPersonalAccessToken({
          name: name.trim(),
          scopes: [scope],
          ...(expiresAt ? { expires_at: expiresAt } : {}),
        }),
      );
    } catch (err) {
      setError(formError(err, gone));
      setSubmitting(false);
    }
  }

  return (
    <form
      className="dash-form dash-box dash-settings-form"
      onSubmit={onSubmit}
      noValidate
      aria-label="New access token"
    >
      <h2>New access token</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="dash-field">
        <label htmlFor="token-name">Name</label>
        <input
          id="token-name"
          aria-describedby="token-name-hint"
          autoComplete="off"
          maxLength={100}
          required
          autoFocus
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <p id="token-name-hint" className="g2-muted dash-hint">
          What it is for, such as “laptop” or “deploy script”. Each of your tokens needs its own name.
        </p>
      </div>
      <fieldset className="dash-choices">
        <legend>Access</legend>
        <label>
          <input type="radio" name="scope" checked={scope === "read"} onChange={() => setScope("read")} />
          <span>
            Read only <span className="g2-muted">— clone and fetch, and reading through the API</span>
          </span>
        </label>
        <label>
          <input type="radio" name="scope" checked={scope === "write"} onChange={() => setScope("write")} />
          <span>
            Read and write <span className="g2-muted">— also push, and changes through the API</span>
          </span>
        </label>
        <p className="g2-muted dash-hint">
          A token can never do more than you can. Repository settings, such as deleting a repository, always need
          you to be signed in.
        </p>
      </fieldset>
      <div className="dash-field">
        <label htmlFor="token-expiry">Expires</label>
        <div className="dash-inline-fields">
          <select id="token-expiry" value={expiry} onChange={(e) => setExpiry(e.target.value as Expiry)}>
            {expiryChoices.map((c) => (
              <option key={c.value} value={c.value}>
                {c.label}
              </option>
            ))}
          </select>
          {expiry === "custom" && (
            <input
              type="date"
              aria-label="Expiry date"
              min={localDate(1)}
              value={date}
              onChange={(e) => setDate(e.target.value)}
            />
          )}
        </div>
        {expiry === "never" && (
          <p className="g2-muted dash-hint">A token without an expiry works until you revoke it.</p>
        )}
      </div>
      <div className="dash-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!ready || submitting}>
          {submitting ? "Creating…" : "Create token"}
        </button>
        <button type="button" className="g2-button" onClick={onCancel} disabled={submitting}>
          Cancel
        </button>
      </div>
    </form>
  );
}

// expiresAtFor turns the form's choice into expires_at: a number of days
// from now, the end of a chosen day in the viewer's time zone, or nothing.
export function expiresAtFor(expiry: string, date: string, now = Date.now()): string | undefined {
  if (expiry === "never") return undefined;
  if (expiry === "custom") return new Date(`${date}T23:59:59`).toISOString();
  return new Date(now + Number(expiry) * 86_400_000).toISOString();
}

// localDate is today plus days as YYYY-MM-DD in the viewer's time zone, for
// a date input's min.
function localDate(days: number): string {
  const d = new Date();
  d.setDate(d.getDate() + days);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
