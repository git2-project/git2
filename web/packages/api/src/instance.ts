import { request } from "./client";

// PublicInstance is what anyone may read before signing in.
export interface PublicInstance {
  // How the instance calls itself, for example "Acme Git"; "git2" until an
  // admin sets it.
  name: string;
}

// getPublicInstance reads the instance's name without a session, for the
// sign-in pages (GET /api/auth/instance).
export async function getPublicInstance(signal?: AbortSignal): Promise<PublicInstance> {
  const res = await request("/api/auth/instance", { signal });
  return (await res.json()) as PublicInstance;
}
