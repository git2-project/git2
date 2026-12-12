import { request } from "./client";
import type { components, operations } from "./generated/admin-api";

// Client for admin-api (contracts/admin-api/openapi.yaml). Every call needs
// the admin instance role; the server checks it on each request, so a 403
// can come at any time, for example after another admin demoted the caller.
// Every type comes from the generated file, so a contract change shows up
// here as a type error.

type Schemas = components["schemas"];

export type InstanceRole = Schemas["InstanceRole"];
export type TeamRole = Schemas["TeamRole"];
export type AdminUser = Schemas["AdminUser"];
export type AdminUserDetail = Schemas["AdminUserDetail"];
export type UpdateUserRequest = Schemas["UpdateUserRequest"];
// role has a default in the contract, so the generated type marks it
// required; the server makes a "user" when it is left out.
export type CreateUserRequest = Omit<Schemas["CreateUserRequest"], "role"> &
  Partial<Pick<Schemas["CreateUserRequest"], "role">>;

type Ok<Op extends keyof operations> = operations[Op] extends {
  responses: { 200: { content: { "application/json": infer T } } };
}
  ? T
  : never;

export type UserPage = Ok<"listUsers">;

export interface ListUsersOptions {
  // Case-insensitive prefix of the username or the email.
  query?: string;
  role?: InstanceRole;
  active?: boolean;
  pageSize?: number;
  pageToken?: string;
  signal?: AbortSignal;
}

type Query = Record<string, string | number | boolean | undefined>;

function url(path: string, query: Query = {}): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== "") params.set(key, String(value));
  }
  const qs = params.toString();
  return `/api/admin${path}${qs ? `?${qs}` : ""}`;
}

async function send<T>(
  path: string,
  method: string,
  body: unknown,
): Promise<T> {
  const res = await request(path, { method, body, auth: true });
  return (await res.json()) as T;
}

// listUsers lists users, oldest first, a page at a time.
export async function listUsers(
  opts: ListUsersOptions = {},
): Promise<UserPage> {
  const path = url("/users", {
    q: opts.query,
    role: opts.role,
    active: opts.active,
    page_size: opts.pageSize,
    page_token: opts.pageToken,
  });
  const res = await request(path, { auth: true, signal: opts.signal });
  return (await res.json()) as UserPage;
}

// getUser returns one user with their teams.
export async function getUser(
  id: string,
  signal?: AbortSignal,
): Promise<AdminUserDetail> {
  const res = await request(url(`/users/${encodeURIComponent(id)}`), {
    auth: true,
    signal,
  });
  return (await res.json()) as AdminUserDetail;
}

// createUser creates an account with an initial password. A bad email,
// username or password is a 400 and a taken one a 409, both with a message
// to show.
export function createUser(body: CreateUserRequest): Promise<AdminUser> {
  return send(url("/users"), "POST", body);
}

// updateUser changes the email or role, or disables or enables the account.
// Disabling ends every session of the user at once. A 409 says why the
// change was refused (the caller's own account, the last admin, a taken
// email). After a 5xx part of the change may be saved: read the user again.
export function updateUser(
  id: string,
  body: UpdateUserRequest,
): Promise<AdminUser> {
  return send(url(`/users/${encodeURIComponent(id)}`), "PATCH", body);
}

export type OidcProvider = Schemas["OidcProvider"];
export type CreateOidcProviderRequest = Omit<
  Schemas["CreateOidcProviderRequest"],
  "enabled"
> &
  Partial<Pick<Schemas["CreateOidcProviderRequest"], "enabled">>;
export type UpdateOidcProviderRequest = Schemas["UpdateOidcProviderRequest"];

// listOidcProviders returns every OIDC provider, enabled or not, oldest first
// (FR-21). It works without GIT2_SECRET_KEY; saving one does not (503).
export async function listOidcProviders(
  signal?: AbortSignal,
): Promise<OidcProvider[]> {
  const res = await request(url("/oidc-providers"), { auth: true, signal });
  return ((await res.json()) as { providers: OidcProvider[] }).providers;
}

export async function getOidcProvider(
  id: string,
  signal?: AbortSignal,
): Promise<OidcProvider> {
  const res = await request(url(`/oidc-providers/${encodeURIComponent(id)}`), {
    auth: true,
    signal,
  });
  return (await res.json()) as OidcProvider;
}

// createOidcProvider checks the issuer's discovery document before saving;
// a failed check is a 400 with the reason.
export function createOidcProvider(
  body: CreateOidcProviderRequest,
): Promise<OidcProvider> {
  return send(url("/oidc-providers"), "POST", body);
}

// updateOidcProvider changes a provider. Leaving client_secret out keeps the
// stored one; the issuer and client ID cannot change while accounts are
// linked (409).
export function updateOidcProvider(
  id: string,
  body: UpdateOidcProviderRequest,
): Promise<OidcProvider> {
  return send(url(`/oidc-providers/${encodeURIComponent(id)}`), "PATCH", body);
}

// deleteOidcProvider deletes the provider and its identity links; the
// accounts stay.
export async function deleteOidcProvider(id: string): Promise<void> {
  await request(url(`/oidc-providers/${encodeURIComponent(id)}`), {
    method: "DELETE",
    auth: true,
  });
}

export type Team = Schemas["Team"];
export type TeamPage = Ok<"listTeams">;
export type TeamMember = Schemas["TeamMember"];
export type TeamMemberPage = Ok<"listTeamMembers">;
export type CreateTeamRequest = Omit<
  Schemas["CreateTeamRequest"],
  "description"
> &
  Partial<Pick<Schemas["CreateTeamRequest"], "description">>;
export type UpdateTeamRequest = Schemas["UpdateTeamRequest"];

export interface ListTeamsOptions {
  // Prefix of the team name.
  query?: string;
  pageSize?: number;
  pageToken?: string;
  signal?: AbortSignal;
}

// listTeams lists teams, oldest first, a page at a time (FR-15).
export async function listTeams(
  opts: ListTeamsOptions = {},
): Promise<TeamPage> {
  const path = url("/teams", {
    q: opts.query,
    page_size: opts.pageSize,
    page_token: opts.pageToken,
  });
  const res = await request(path, { auth: true, signal: opts.signal });
  return (await res.json()) as TeamPage;
}

export async function getTeam(id: string, signal?: AbortSignal): Promise<Team> {
  const res = await request(url(`/teams/${encodeURIComponent(id)}`), {
    auth: true,
    signal,
  });
  return (await res.json()) as Team;
}

// createTeam makes a team; a taken name is a 409 with a message to show.
export function createTeam(body: CreateTeamRequest): Promise<Team> {
  return send(url("/teams"), "POST", body);
}

export function updateTeam(id: string, body: UpdateTeamRequest): Promise<Team> {
  return send(url(`/teams/${encodeURIComponent(id)}`), "PATCH", body);
}

// deleteTeam deletes the team and its memberships; its users stay.
export async function deleteTeam(id: string): Promise<void> {
  await request(url(`/teams/${encodeURIComponent(id)}`), {
    method: "DELETE",
    auth: true,
  });
}

export async function listTeamMembers(
  teamId: string,
  opts: { pageSize?: number; pageToken?: string; signal?: AbortSignal } = {},
): Promise<TeamMemberPage> {
  const path = url(`/teams/${encodeURIComponent(teamId)}/members`, {
    page_size: opts.pageSize,
    page_token: opts.pageToken,
  });
  const res = await request(path, { auth: true, signal: opts.signal });
  return (await res.json()) as TeamMemberPage;
}

// putTeamMember adds the user to the team, or changes their team role.
export function putTeamMember(
  teamId: string,
  userId: string,
  role: TeamRole,
): Promise<TeamMember> {
  return send(
    url(
      `/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(userId)}`,
    ),
    "PUT",
    { role },
  );
}

export async function removeTeamMember(
  teamId: string,
  userId: string,
): Promise<void> {
  await request(
    url(
      `/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(userId)}`,
    ),
    {
      method: "DELETE",
      auth: true,
    },
  );
}
