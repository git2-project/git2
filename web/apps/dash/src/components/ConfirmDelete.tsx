import { useState } from "react";

interface ConfirmDeleteProps {
  // The button's word: "Revoke", "Delete".
  action: string;
  // What the item is called, for the button's accessible name: "Revoke laptop".
  name: string;
  // The question asked before the second click.
  question: string;
  // Runs the deletion; a thrown error's text comes from errorText.
  onConfirm: () => Promise<void>;
  errorText: (err: unknown) => string;
}

// ConfirmDelete is a list row's delete button that asks once, in place,
// before it acts. On failure it shows why and stays, so the user can retry.
export function ConfirmDelete({ action, name, question, onConfirm, errorText }: ConfirmDeleteProps) {
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function confirm() {
    setBusy(true);
    setError(null);
    try {
      await onConfirm();
      // The row goes away on success; nothing to reset.
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  }

  if (!asking) {
    return (
      <button
        type="button"
        className="g2-button dash-danger"
        aria-label={`${action} ${name}`}
        onClick={() => setAsking(true)}
      >
        {action}
      </button>
    );
  }
  return (
    <div className="dash-confirm" role="group" aria-label={`${action} ${name}?`}>
      <span>{question}</span>
      <div className="dash-actions">
        <button type="button" className="g2-button dash-danger" disabled={busy} onClick={() => void confirm()}>
          {busy ? `${action}…` : action}
        </button>
        <button
          type="button"
          className="g2-button"
          disabled={busy}
          onClick={() => {
            setAsking(false);
            setError(null);
          }}
        >
          Cancel
        </button>
      </div>
      {error && (
        <p className="g2-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
