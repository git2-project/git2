import { ApiError } from "@git2/api";
import { useState } from "react";
import { errorText } from "../../lib/errors";

export const providerNotFound = "This sign-in provider does not exist.";

// oidcErrorText is errorText, plus the one 503 an admin can act on: OIDC is
// off until the operator sets GIT2_SECRET_KEY and GIT2_EXTERNAL_URL.
export function oidcErrorText(err: unknown): string {
  if (err instanceof ApiError && err.status === 503 && err.message.includes("GIT2_SECRET_KEY")) {
    return "Single sign-on is off on this instance: the operator has to set GIT2_SECRET_KEY and GIT2_EXTERNAL_URL in git2.yaml and restart git2.";
  }
  return errorText(err, providerNotFound);
}

// The slug rule of admin-api (team names and usernames): checked here only
// to say so early.
export const slugPattern = /^[a-z0-9][a-z0-9_-]{2,38}$/;

// CopyField shows a value to paste elsewhere, with a Copy button.
export function CopyField({ id, label, value }: { id: string; label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="admin-field">
      <label htmlFor={id}>{label}</label>
      <div className="admin-input-row">
        <input id={id} value={value} readOnly onFocus={(e) => e.target.select()} />
        <button
          type="button"
          className="g2-button"
          onClick={() => {
            void navigator.clipboard?.writeText(value).then(
              () => setCopied(true),
              () => setCopied(false),
            );
          }}
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
    </div>
  );
}
