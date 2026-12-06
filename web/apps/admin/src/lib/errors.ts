import { ApiError } from "@git2/api";

// errorText turns a failed admin-api call into text for people. admin-api
// writes its 400 and 409 messages for the admin ("the last active admin
// cannot be demoted or disabled"), so they are shown as they come.
export function errorText(err: unknown, notFound = "Not found."): string {
  if (err instanceof ApiError) {
    if (err.status === 400 || err.status === 409) return sentence(err.message);
    // The role is read on every request: another admin may have demoted
    // the caller since the page loaded.
    if (err.status === 403) return "Your account does not have the admin role (any more).";
    if (err.status === 404) return notFound;
    if (err.status === 0) return "git2 could not be reached. Check your connection and try again.";
  }
  return "Something went wrong on the server. Try again in a moment.";
}

function sentence(s: string): string {
  const t = s.trim();
  if (!t) return "The request was refused.";
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? "" : ".");
}
