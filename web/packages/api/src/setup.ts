import type { User } from "./auth";
import { request } from "./client";

// First-admin setup (docs/design/identity-v0.md, "The first admin"). Both
// calls work without a session: on a fresh install nobody can sign in yet.

// getSetupStatus tells whether the first admin still has to be created.
export async function getSetupStatus(signal?: AbortSignal): Promise<{ needsSetup: boolean }> {
  const res = await request("/api/setup/status", { signal });
  const body = (await res.json()) as { needs_setup: boolean };
  return { needsSetup: body.needs_setup };
}

export interface CreateFirstAdminRequest {
  // The one-time token git2 prints in its log at startup (or
  // GIT2_SETUP_TOKEN). Not stored anywhere in the browser.
  setupToken: string;
  email: string;
  username: string;
  password: string;
}

// createFirstAdmin makes the first admin. It answers 403 for a wrong or
// expired token and 409 once setup is done; the messages are auth-svc's. It
// does not sign in: the caller does that with the password, as after a
// registration.
export async function createFirstAdmin(req: CreateFirstAdminRequest): Promise<User> {
  const res = await request("/api/setup/admin", {
    method: "POST",
    body: { setup_token: req.setupToken, email: req.email, username: req.username, password: req.password },
  });
  return (await res.json()) as User;
}
