import { request, withRefreshLock } from "./client";
import { ApiError } from "./errors";
import { clearTokens, loadTokens, storeTokensFrom } from "./tokens";

// User is auth-svc's UserResponse.
export interface User {
  id: string;
  email: string;
  username: string;
  // The instance role. Admin shows its pages only to "admin"; the server
  // checks the role on every admin-api call anyway.
  role: "admin" | "user";
  created_at: string;
}

export function hasSession(): boolean {
  return loadTokens() !== null;
}

export async function login(email: string, password: string): Promise<User> {
  const res = await request("/api/auth/login", { method: "POST", body: { email, password } });
  if (!storeTokensFrom(res)) throw new ApiError(500, "sign-in response had no tokens");
  const body = (await res.json()) as { user: User };
  return body.user;
}

// SignInProvider is an enabled OIDC provider, for a sign-in button.
export interface SignInProvider {
  slug: string;
  display_name: string;
}

// listSignInProviders returns the enabled OIDC providers, by display name.
// The list is empty when single sign-on is not set up.
export async function listSignInProviders(signal?: AbortSignal): Promise<SignInProvider[]> {
  const res = await request("/api/auth/oidc/providers", { signal });
  const body = (await res.json()) as { providers: SignInProvider[] };
  return body.providers;
}

// oidcStartUrl is where a provider's sign-in button goes: a full page load,
// since auth-svc answers with a redirect to the provider. returnTo is the
// full path to come back to, Admin's /admin prefix included: auth-svc picks
// the plane's callback page from it.
export function oidcStartUrl(slug: string, returnTo: string): string {
  return `/api/auth/oidc/${encodeURIComponent(slug)}/start?${new URLSearchParams({ return_to: returnTo })}`;
}

export interface OidcSignIn {
  user: User;
  // The full path where the sign-in started, always a path on this instance.
  returnTo: string;
}

// exchangeOidcCode trades the one-time code from the callback URL for a token
// pair. The browser sends the binding cookie that /start set, so the code
// works only in the browser that started the sign-in.
export async function exchangeOidcCode(code: string): Promise<OidcSignIn> {
  const res = await request("/api/auth/oidc/exchange", { method: "POST", body: { code } });
  if (!storeTokensFrom(res)) throw new ApiError(500, "sign-in response had no tokens");
  const body = (await res.json()) as { user: User; return_to: string };
  return { user: body.user, returnTo: body.return_to };
}

export async function register(email: string, username: string, password: string): Promise<User> {
  const res = await request("/api/auth/register", {
    method: "POST",
    body: { email, username, password },
  });
  return (await res.json()) as User;
}

export async function me(): Promise<User> {
  const res = await request("/api/auth/me", { auth: true });
  return (await res.json()) as User;
}

// logout revokes the session on the server and always clears it locally, even
// when the server cannot be reached. It waits for any refresh in flight (in
// this tab or another) so it clears and revokes the newest pair.
export async function logout(): Promise<void> {
  const tokens = await withRefreshLock(async () => {
    const current = loadTokens();
    clearTokens();
    return current;
  });
  if (!tokens) return;
  try {
    await fetch("/api/auth/logout", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${tokens.access}`,
      },
      body: JSON.stringify({ refresh_token: tokens.refresh }),
    });
  } catch {
    // Local sign-out already happened; the tokens expire on their own.
  }
}
