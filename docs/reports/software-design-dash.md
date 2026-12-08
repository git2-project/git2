# Software Design Report: Dash lane (Dash and dash-api)

This is the Dash lane's section of the Software Design Report (WBS-18.6, due 7 Dec 2026).

- **Author:** Bilge Bostanbaşı (Dash owner).
- **Editor:** Abdullah Akcan.
- **What it describes:** the design as built in git2 on 7 Dec 2026. That covers `dev/main` and the open PRs #76 and #81. The pipeline and merge request parts are built for the M3 demo on 11 Dec and wait for review; each is marked (M3) where it appears.
- **Requirements it meets** (Requirements Specification):
  - FR-16, FR-25, FR-26, FR-30 to FR-32, FR-38 to FR-49, FR-56 to FR-60, FR-97 and FR-98;
  - UC-10, UC-12, UC-16 to UC-20 and UC-22.

Headings are numbered from 1 here; the editor renumbers them into the report.

## 1. Purpose and scope

Developers work in Dash: they browse repositories and code, open and merge merge requests (MRs), track issues and follow pipelines. The lane owns two parts, both in the git2 repository:

- **Dash** (`web/apps/dash`) is the React and TypeScript single-page app. It shares the sign-in page, the UI kit (`web/packages/ui`) and the API client (`web/packages/api`) with the Admin console (WBS-2.2).
- **dash-api** (`dash-api/`, Go package `dashapi`) is the REST API behind Dash. The `git2` binary mounts it under `/api`, next to auth-svc. It does three things:
  - it decides who may do what to a repository;
  - it stores the data that belongs to no other service: visibility, grants, MRs and approvals, and later issues;
  - it turns the gRPC services of the Git core and CI lanes into REST.

Out of scope here: git-svc (Git core), ci-svc (CI lane), auth-svc (Identity) and the gateway (Platform). They are described in their own sections; this one covers only how Dash uses them.

| WBS | Part | State on 7 Dec |
|---|---|---|
| 2.2 | Dash and Admin shells, shared sign-in | Merged (#8) |
| 6.1 | Repository list, create and delete; code browser | Merged (#32, #57, #61) |
| 6.1, FR-16 | Repository access v0 | Design merged (#56); code in review (#76, #81) |
| 10.5 | Pipeline list, pipeline graph, job log | Built for M3; waiting for review |
| 8.2 | MRs: open, diff, approve, merge | Part 1 built for M3, waiting for review; inline comments follow |
| 9.1 | Issues, labels, milestones, notifications | Contract drafted; code not started |

## 2. Architecture

### 2.1 Components

```mermaid
flowchart LR
  browser["Browser<br/>Dash (and Admin)"]
  gw["gateway<br/>authenticates /api/*"]
  subgraph bin["git2 binary"]
    dash["dash-api"]
    auth["auth-svc<br/>users, teams, tokens"]
  end
  pg[("PostgreSQL<br/>schema dash_api")]
  gitsvc["git-svc<br/>git.v1"]
  ci["ci-svc<br/>ci.v1, port 9090"]
  redis[("Redis")]
  browser -- "REST + SSE, bearer token" --> gw
  gw --> dash
  dash -- "Go calls in process" --> auth
  dash -- "SQL" --> pg
  dash -- "gRPC" --> gitsvc
  dash -- "gRPC (M3)" --> ci
  auth --> redis
  gw -. "Git routes: same Access rule (#71)" .-> pg
```

| Component | Responsibility | State it holds |
|---|---|---|
| Dash | Pages and routing; syntax highlighting (Shiki, loaded lazily); diffs; downloads; the live log | Only the token pair, in `localStorage` (`git2.tokens`), shared with Admin |
| `packages/api` | The one HTTP client. It adds the bearer token, refreshes the session once for all tabs behind a Web Lock (`git2.refresh`) and clears tokens only on a 401. Its types are generated from the contract | None |
| dash-api | Finds the repository, checks access on every call, calls git-svc and ci-svc, and stores what no other service owns | Schema `dash_api` in PostgreSQL |
| auth-svc | Signs users in and owns users and teams. dash-api calls its exported functions (`RequireAuth`, `FindByUsername`, `FindByID`, `FindByEmail`, `UserTeams`, `FindTeam`) and never reads `auth_svc` with SQL | Not Dash's |

### 2.2 Why dash-api decides access

- **Nobody else checks.** git-svc and ci-svc trust their callers and check nothing (git2-codeplane ADR 0012; git2-runner `docs/api/overview.md`). The gateway authenticates but does not authorize.
- **dash-api already sees every request.** Every Dash request for a repository goes through dash-api, which knows both the user and the repository.
- **So the rule lives in dash-api,** as one Go function, `Access.Level` (`docs/design/repo-access-v0.md`). The gateway will import the same function for `git clone`, `fetch` and `push` (#71), so the web and Git always agree.
- **git.v1 stays free of permissions,** as Git core asked.
- **Teams stay in auth-svc.**

### 2.3 Main design decisions

| Decision | Recorded in | Main reason |
|---|---|---|
| Contract first: `contracts/dash-api/openapi.yaml` (OpenAPI 3.1), a Prism mock, TypeScript types generated with openapi-typescript | WBS-1.1, NFR-28 | Dash could be built against the mock before the backend existed |
| dash-api is a package in the one `git2` binary | git2 `CLAUDE.md` | auth-svc is a function call away; one image to deploy |
| dash-api stores visibility and grants in `dash_api`; one rule serves the web and Git | `repo-access-v0.md` | See 2.2 |
| Fail closed: a repository without a row is private, and a failed check is a 503 | `repo-access-v0.md`, NFR-22 | A fault must not open a repository, sign the user out (401) or look like a deletion (404) |
| Below read a repository is a 404; below the level a route needs, a 403 | FR-16, FR-97 | A user who cannot read a private repository cannot tell that it exists |
| No git-svc events in v0: dash-api writes its row when it creates a repository and cleans up rows left behind when it meets them | `repo-access-v0.md` | Following events would need a gRPC server, an inbox and Compose changes |
| Downloads: `fetch` plus a Blob URL; a 10 MiB cap; `attachment`, `nosniff`, a `sandbox` CSP and `private` caching | Contract README, question 6 (agreed with Platform) | `<a>` cannot send the bearer token; a download must finish within the 30 s request timeout; a file must never run as a page on the git2 origin |
| Live logs as server-sent events (SSE) read with `fetch`, in windows under 30 s that resume by offset | This design (M3) | `EventSource` cannot send the bearer token, and every request ends at 30 s |
| MR state lives in `dash_api`; commits and diffs are read live from git-svc | This design (M3) | git-svc has no notion of an MR; Git stays the single source of truth for commits |

### 2.4 The web app

- **Stack:** Vite, React and react-router.
- **Routes:**
  - `/sign-in`;
  - `/` (repository list) and `/new`;
  - under `/:owner/:repo`: the tree, `blob/:ref/*`, `commits/:ref`, `commit/:sha` and `settings`.
  - M3 adds `pipelines`, `pipelines/:id`, `jobs/:id`, `merge-requests`, `merge-requests/new` and `merge-requests/:number` under the repository.
- **State in the URL:** branch, path and filters live in the URL, so a copied link shows the same page (FR-47).

## 3. Data design

### 3.1 Schema `dash_api`

Created by git2's migrations:

- `012_dash_api_repo_access.sql` (in review, #76);
- `014_dash_api_merge_requests.sql` (M3).

Only dash-api reads these tables.

```mermaid
erDiagram
  REPOSITORIES ||--o{ REPOSITORY_GRANTS : "grants"
  REPOSITORIES ||--o{ MERGE_REQUESTS : "has"
  MERGE_REQUESTS ||--o{ MERGE_REQUEST_APPROVALS : "approved by"
  REPOSITORIES {
    uuid repo_id PK "git-svc's ID"
    uuid owner_id "auth-svc user"
    text lower_name "UK with owner_id"
    text visibility "private | internal"
    int mr_seq "014: last MR number"
  }
  REPOSITORY_GRANTS {
    uuid id PK
    uuid repo_id FK
    uuid user_id "or team_id, never both"
    uuid team_id
    text level "read | write | maintain"
    uuid granted_by
  }
  MERGE_REQUESTS {
    uuid id PK
    uuid repo_id FK
    int number "UK with repo_id"
    text title
    text description
    text state "open | closed | merged"
    uuid author_id
    text source_branch
    text target_branch
    text merging_sha "pending merge: source commit"
    uuid merging_by "pending merge: who"
    text merge_strategy "merge_commit | squash | fast_forward"
    uuid merged_by
    timestamptz merged_at
    text diff_base_sha "saved at merge"
    text source_sha "saved at merge"
    text merge_commit_sha "new target commit"
  }
  MERGE_REQUEST_APPROVALS {
    uuid merge_request_id PK
    uuid user_id PK
    text sha "source commit approved"
  }
```

- **IDs only, no foreign keys into other schemas.** Repositories are git-svc's and users and teams are auth-svc's (NFR-31). Names are looked up when a page is read.
- **No row means private.** dash-api writes the row right after git-svc creates the repository. If that write fails, the repository stays private to its owner, which is safe. A grant or the first MR writes a missing row too.
- **Teams.** A grant goes to exactly one user or one team (a CHECK constraint). The grants of a team that auth-svc deleted match nobody, and dash-api deletes them when it meets them.
- **MR numbers** (`!n`, FR-38) come from `mr_seq`. It is raised in the same transaction as the insert, so numbers per repository are dense and never reused. Issues (WBS-9.1) get a counter of their own.
- **One open MR per pair.** A partial unique index allows only one open MR for each source and target branch.
- **A merged MR keeps its commits.** It saves the commit its diff is measured from (`diff_base_sha`) and the source commit, so its diff still shows after the source branch is deleted.
- **A pending merge is recorded.** Before dash-api asks git-svc to merge, it saves the source commit, who asked and how (`merging_sha`, `merging_by`, `merging_strategy`). Section 5.2 shows why.
- **What dash-api does not store:**
  - commits, branches and diffs belong to git-svc;
  - pipelines, logs and artifacts belong to ci-svc;
  - users, teams and tokens belong to auth-svc.

### 3.2 Access levels

The levels are `read` < `write` < `maintain`. A user's level is the highest of:

1. `maintain` for the owner;
2. a direct grant;
3. a grant to one of the user's teams;
4. `read` on an `internal` repository.

`Access.Level` makes two queries (the user's teams, then the grants) and caches nothing, so a revoked grant counts on the next request.

Repository lists take two paths:

- **The caller's own list** is git-svc's list, unchanged.
- **Another owner's list** is read from `dash_api` with the access rule inside the query, sorted by name. It uses dash-api's own page token (`r1.`…), because a git-svc token names a repository the caller may not see.

## 4. Interface design

The REST contract is `contracts/dash-api/openapi.yaml`, served at `/api`. Every handler decodes its body with `httpx.DecodeJSON` (unknown fields and bodies over 64 KiB are rejected). Errors are `{"error": "..."}`, except that a refused merge also carries a `reason`.

| Group | Routes under `/api` | Level |
|---|---|---|
| Repositories | `GET`, `POST /repos`; `GET`, `PATCH`, `DELETE /repos/{owner}/{repo}` | Signed in; read, maintain, maintain |
| Access | `GET …/access`; `PUT`, `DELETE …/access/users/{username}` and `…/access/teams/{team_id}` | Read; maintain |
| Code | `…/branches`, `…/tags`, `…/tree`, `…/blob`, `…/raw`, `…/commits`, `…/commits/{sha}` | Read |
| Pipelines (M3) | `GET …/pipelines`, `…/pipelines/{id}`, `…/jobs/{id}`, `…/jobs/{id}/log` (SSE), `…/jobs/{id}/artifacts`, `…/jobs/{id}/artifacts/{name}`; `POST …/pipelines/{id}/cancel`, `…/pipelines/{id}/retry`, `…/jobs/{id}/retry` | Read; write for the `POST`s |
| MRs (M3) | `GET …/compare`, `…/merge-requests` (state filter), `…/merge-requests/{n}`, `…/merge-requests/{n}/diff`; `POST …/merge-requests`; `PATCH …/merge-requests/{n}` (title, description, close, reopen); `POST`, `DELETE …/approvals`; `POST …/merge` | Read; write for changes |
| Issues, comments, notifications | Draft in the contract | WBS-9.1 |

**Calls dash-api makes:**

| Service | Calls | Used for |
|---|---|---|
| git-svc, `git.v1` (v0.4.0) | `CreateRepository`, `FindRepository`, `GetRepository`, `ListRepositories`, `DeleteRepository`, `ListBranches`, `ListTags`, `GetTree`, `GetBlob`, `GetRawBlob`, `ListCommits`, `GetCommit` | Repositories and code |
| git-svc, `git.v1` (v0.5.0, #78) | `CompareRefs`, `CheckMerge`, `MergeBranches` (git2-codeplane ADR 0017) | MRs |
| ci-svc, `ci.v1` `PipelineService` | `ListPipelines`, `GetPipeline`, `CancelPipeline`, `TriggerPipeline` (manual, to run a whole pipeline again), `GetJob`, `RetryJob`, `StreamJobLog`, `ListArtifacts`, `DownloadArtifact` | Pipelines |

**Rules every route keeps:**

- **IDs from another repository.** A pipeline or job ID in the URL must belong to the repository in the URL. dash-api compares the pipeline's `repository_id`, and otherwise answers 404. Without this, a reader of one repository could read another repository's logs, because ci-svc checks nothing.
- **Mapping gRPC codes.**

  | gRPC code | HTTP status |
  |---|---|
  | `NOT_FOUND` | 404 |
  | `INVALID_ARGUMENT` | 400 |
  | `ALREADY_EXISTS`, `FAILED_PRECONDITION`, `ABORTED` | 409 |
  | `UNAVAILABLE`, `DEADLINE_EXCEEDED`, `UNAUTHENTICATED`, `PERMISSION_DENIED` | 503 |

  An upstream `UNAUTHENTICATED` becomes a 503, never a 401, so a broken service never signs users out (NFR-22).
- **Timeouts.** Each gRPC call gets 25 s, under the router's 30 s timeout. Lists take at most 100 items per page (default 50). Downloads stop at 10 MiB with a 413.

## 5. Dynamic behaviour

### 5.1 A repository request

```mermaid
sequenceDiagram
  autonumber
  participant B as Dash
  participant G as gateway
  participant D as dash-api
  participant A as auth-svc
  participant P as PostgreSQL
  participant S as git-svc
  B->>G: GET /api/repos/ada/tool/tree?ref=main
  G->>D: forward (token valid)
  D->>A: RequireAuth: signature, revoked, disabled
  D->>A: FindByUsername("ada")
  D->>S: FindRepository(owner_id, "tool")
  D->>A: UserTeams(caller)
  D->>P: visibility and grants for caller and teams
  alt level below read
    D-->>B: 404 repository not found
  else level below the route's
    D-->>B: 403
  else allowed
    D->>S: GetTree(repo_id, "main", "")
    D-->>B: 200 tree
  end
```

An unknown owner, an unknown repository and a level below read all answer the same 404, with the same body.

### 5.2 Merging an MR (M3)

```mermaid
sequenceDiagram
  autonumber
  participant B as Dash
  participant D as dash-api
  participant S as git-svc
  participant C as ci-svc
  participant P as PostgreSQL
  B->>D: GET …/merge-requests/7
  D->>S: CheckMerge(source, target)
  D->>C: ListPipelines(ref = source, 1 per page)
  D-->>B: MR, approvals, mergeable + reason, pipeline
  Note over B: a blocked merge disables the button with its reason (FR-43), a failed pipeline adds a warning (FR-59)
  B->>D: POST …/merge {strategy, sha}
  D->>D: write level, MR open
  D->>S: CheckMerge(source, target)
  D->>P: record the attempt (merging_sha = sha, who, strategy)
  D->>S: MergeBranches(strategy, expected_source_sha = sha, author, merger_id)
  alt merged
    S-->>D: old and new target SHA
    D->>P: state = merged, SHAs, merged_by
    D-->>B: 200 MR
    S--)C: RepositoryPushed (target), so the target's pipeline starts
  else refused
    D->>P: clear the attempt
    D-->>B: 409 {reason: conflicts, source_moved, fast_forward_impossible, …}
  else no answer
    D-->>B: 503, the attempt stays recorded
  end
```

- **`sha` is the commit the reviewer saw.** A push after the page loaded makes the merge fail with `SOURCE_MOVED`; it never merges unseen code.
- **A merge whose answer was lost is finished later.** git-svc may merge and then the answer, or PostgreSQL's save, may be lost. The MR stays open with the attempt recorded. The next read gets `ALREADY_MERGED` from `CheckMerge` with the source still at the recorded commit, and dash-api marks the MR merged. Without a recorded attempt, `ALREADY_MERGED` only says why the MR cannot be merged: `CheckMerge` compares files, not commits, so it is no proof that this MR was merged. A repeated merge request ends the same way and never makes a second commit; once the MR is merged at that `sha`, the repeat answers `200` with the merged MR.
- **A failed pipeline warns and does not block** (FR-59).
- **Branch rules come later.** Required approvals and allowed mergers wait for the branch rules of WBS-7.1. Until then a merge needs `write`, and approvals are recorded and shown (FR-41). The author cannot approve their own MR.

An MR's states:

```mermaid
stateDiagram-v2
  direction LR
  [*] --> open: POST (write)
  open --> closed: PATCH state=closed
  closed --> open: PATCH state=open, if no other open MR has the same branches
  open --> merged: POST …/merge, or a recorded merge found done
  merged --> [*]
```

### 5.3 Following a live log (M3)

```mermaid
sequenceDiagram
  autonumber
  participant B as Dash
  participant D as dash-api
  participant C as ci-svc
  B->>D: GET …/jobs/{id}/log?offset=0 (fetch, bearer token)
  D->>C: GetJob, GetPipeline (does the job belong to this repository?)
  D->>C: StreamJobLog(job, offset 0, follow)
  loop for up to 25 s
    C-->>D: {offset, data}
    D-->>B: event: log, id: next offset, data: base64 bytes (flushed at once)
  end
  alt job finished and every byte sent
    D-->>B: event: end
  else window over
    D-->>B: event: more, id: offset
    B->>D: GET …/log?offset=… (next window)
  end
```

- **Why windows.** Every request ends at 30 s (dash-api's router and the gateway), so the stream is cut on purpose at about 25 s and resumed from the offset. No byte is lost or repeated.
- **Why base64.** A chunk may end in the middle of a UTF-8 character, so the bytes travel as base64. Dash decodes them with a streaming `TextDecoder` and turns ANSI colour codes into styled text.
- **Speed.** ci-svc forwards output in well under a second and dash-api flushes each event at once, which keeps a log line within the 2 s of NFR-14.

### 5.4 Failures

| What fails | What the user sees |
|---|---|
| PostgreSQL or auth-svc during the access check | 503 "service unavailable, try again"; the user stays signed in and nothing looks deleted |
| git-svc down or slow | 503 after at most 25 s; pages show a retry |
| ci-svc down, or no address configured | Pipeline pages show that pipelines are unavailable. The MR page loads without its pipeline badge |
| The `dash_api` row is missing | The repository is private to its owner until the row is written |
| A download over 10 MiB, or one cut by the 30 s timeout | 413 with "use git clone", or a failed download; never a short file that looks complete |
| A source push during review | The MR's diff is read live, so it updates (FR-39). A merge with the old `sha` is refused with `source_moved` |
| git-svc merges but its answer is lost | 503 on the merge; the next read of the MR shows it merged |

## 6. Quality attributes

| Attribute | How the design meets it |
|---|---|
| Security | Access is checked on every call by one function shared with Git routes, and fails closed. Private repositories and IDs from other repositories answer 404. Files are served as sandboxed downloads. Tokens are sent only as headers, never in URLs. Refresh is serialized across tabs |
| Reliability | Faults answer 5xx, never 401 (NFR-22). A merge cannot overwrite a concurrent push (`expected_source_sha`), and one whose answer was lost is finished on the next read. Live logs resume by offset |
| Performance | Access is two indexed queries. Another owner's list is paged in SQL, with at most 8 git-svc lookups at once. Highlighting stops at 256 KiB, and Shiki loads only when a file is opened. This keeps API calls within the 300 ms p95 of NFR-11 |
| Usability and accessibility | One UI kit and sign-in with Admin (NFR-17). Blocked merges say why (FR-43). Filters and positions live in the URL. Empty repositories show the clone commands (FR-98) |
| Maintainability | One owner-approved contract. Types are generated, so Dash and dash-api cannot drift. Handler tests run against fakes of git-svc and ci-svc; Redis code is tested with miniredis; Postgres tests run when `TEST_POSTGRES_DSN` is set; the web code has Vitest tests |

## 7. Still to build

- **For M3 (11 Dec), built and waiting for review:**
  - pipeline pages and their dash-api routes (WBS-10.5);
  - MR part 1 (WBS-8.2): open with a diff preview, list by state, close and reopen, approve, merge with the three strategies, and the latest pipeline on the MR page.
- **After M3:**
  - MR inline and general comments, marked outdated when their lines change (FR-40);
  - deleting the source branch after a merge;
  - branch rules on merge (FR-36, with WBS-7.1);
  - issues, labels, milestones, mentions and live notifications (WBS-9.1, FR-45 to FR-49);
  - the Settings → Access page (#70);
  - the end-to-end tests (WBS-17.2).
- **Open questions:**
  - short-lived signed URLs for files and artifacts over 10 MiB (contract README, question 6);
  - matching commit authors only on verified emails (question 7).
