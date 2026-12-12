import { ApiError } from "@git2/api";

// authErrorMessage turns a failed sign-in or registration into text for the form.
export function authErrorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.status) {
      case 401:
        return "Incorrect email or password.";
      case 403:
        return "This account is disabled. Contact your administrator.";
      case 400:
      case 409:
        return capitalize(err.message);
      case 429:
        return "Too many attempts. Wait a minute and try again.";
    }
  }
  return "git2 is unavailable right now. Try again in a moment.";
}

// ssoErrorMessage explains a sign-in through a provider that came back with
// ?sso_error=<reason> (docs/design/oidc-v0.md, "Errors"). An unknown reason
// reads as "failed".
export function ssoErrorMessage(reason: string): string {
  switch (reason) {
    case "cancelled":
      return "Sign-in was cancelled.";
    case "provider_unavailable":
      return "The sign-in provider is not responding. Try again later, or sign in with your password.";
    case "account_disabled":
      return "This account is disabled. Contact your administrator.";
    case "email_in_use":
      return "An account with this email already exists and can't be linked to this sign-in. Sign in with your password, or ask your administrator.";
    case "email_unverified":
      return "Your sign-in provider has not verified your email address. Verify it there, then try again.";
    case "expired":
      return "This sign-in took too long or was started in another browser. Try again.";
    default:
      return "Sign-in failed. Try again, or ask your administrator.";
  }
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1) + (s.endsWith(".") ? "" : ".");
}
