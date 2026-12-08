import { addSSHKey, deleteSSHKey, listSSHKeys, type SSHKey } from "@git2/api";
import { useState, type FormEvent } from "react";
import { ConfirmDelete } from "../../components/ConfirmDelete";
import { Await } from "../../components/Status";
import { formError } from "../../lib/errors";
import { fullDate, timeAgo } from "../../lib/format";
import { useItems } from "./useItems";

const gone = "This key no longer exists. Reload the page.";

// SSHKeysPage is /settings/keys: the caller's SSH public keys (FR-19, UI-05;
// docs/design/ssh-keys-v0.md). auth-svc checks every key and its 400 and 409
// messages are shown as they come.
export function SSHKeysPage() {
  const { state, add, remove } = useItems(listSSHKeys);
  const [adding, setAdding] = useState(false);

  return (
    <div className="dash-page">
      <div className="dash-page-header-row">
        <p className="g2-muted dash-settings-intro">
          git2 does not serve Git over SSH yet. Keys you add now will work once it does; until then, use HTTPS with
          an access token.
        </p>
        {!adding && (
          <button type="button" className="g2-button g2-primary" onClick={() => setAdding(true)}>
            Add key
          </button>
        )}
      </div>

      {adding && (
        <AddKeyForm
          onAdded={(k) => {
            add(k);
            setAdding(false);
          }}
          onCancel={() => setAdding(false)}
        />
      )}

      <Await state={state}>
        {(keys) =>
          keys.length === 0 ? (
            <p className="dash-box dash-box-message g2-muted">You have no SSH keys.</p>
          ) : (
            <ul className="dash-list" aria-label="SSH keys">
              {keys.map((k) => (
                <KeyRow
                  key={k.id}
                  sshKey={k}
                  onDelete={async () => {
                    await deleteSSHKey(k.id);
                    remove(k.id);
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

function KeyRow({ sshKey, onDelete }: { sshKey: SSHKey; onDelete: () => Promise<void> }) {
  return (
    <li className="dash-list-row">
      <div className="dash-item">
        <p>
          <strong>{sshKey.title}</strong>
          <span className="dash-badge">{sshKey.key_type}</span>
        </p>
        <p className="g2-muted dash-item-meta">
          <code className="dash-sha dash-fingerprint">{sshKey.fingerprint}</code>
          <span title={fullDate(sshKey.created_at)}>Added {timeAgo(sshKey.created_at)}</span>
          {sshKey.last_used_at && (
            <span title={fullDate(sshKey.last_used_at)}>Last used {timeAgo(sshKey.last_used_at)}</span>
          )}
        </p>
      </div>
      <ConfirmDelete
        action="Delete"
        name={sshKey.title}
        question="This key will no longer sign you in. You can add it again later."
        onConfirm={onDelete}
        errorText={(err) => formError(err, gone)}
      />
    </li>
  );
}

function AddKeyForm({ onAdded, onCancel }: { onAdded: (k: SSHKey) => void; onCancel: () => void }) {
  const [key, setKey] = useState("");
  const [title, setTitle] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!key.trim()) return;
    setSubmitting(true);
    setError(null);
    try {
      onAdded(await addSSHKey({ key: key.trim(), ...(title.trim() ? { title: title.trim() } : {}) }));
    } catch (err) {
      setError(formError(err, gone));
      setSubmitting(false);
    }
  }

  return (
    <form className="dash-form dash-box dash-settings-form" onSubmit={onSubmit} noValidate aria-label="Add SSH key">
      <h2>Add an SSH key</h2>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
      <div className="dash-field">
        <label htmlFor="ssh-key">Public key</label>
        <textarea
          id="ssh-key"
          aria-describedby="ssh-key-hint"
          rows={5}
          spellCheck={false}
          autoComplete="off"
          maxLength={16384}
          required
          autoFocus
          placeholder="ssh-ed25519 AAAA… you@laptop"
          value={key}
          onChange={(e) => setKey(e.target.value)}
        />
        <p id="ssh-key-hint" className="g2-muted dash-hint">
          Paste the contents of your <code>.pub</code> file, such as <code>~/.ssh/id_ed25519.pub</code>. Never paste
          the private key. Accepted: Ed25519, ECDSA, their security-key forms, and RSA of 2048 bits or more.
        </p>
      </div>
      <div className="dash-field">
        <label htmlFor="ssh-title">
          Title <span className="g2-muted">(optional)</span>
        </label>
        <input
          id="ssh-title"
          aria-describedby="ssh-title-hint"
          autoComplete="off"
          maxLength={100}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
        <p id="ssh-title-hint" className="g2-muted dash-hint">
          Left empty, the key&apos;s comment is used.
        </p>
      </div>
      <div className="dash-form-actions">
        <button type="submit" className="g2-button g2-primary" disabled={!key.trim() || submitting}>
          {submitting ? "Adding…" : "Add key"}
        </button>
        <button type="button" className="g2-button" onClick={onCancel} disabled={submitting}>
          Cancel
        </button>
      </div>
    </form>
  );
}
