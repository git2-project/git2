# Software Engineering — Requirements Analysis

## Cover Page

| Field | Details |
|---|---|
| **Course** | BLG 411E Software Engineering |
| **Report name** | Requirements Analysis |
| **Project title** | git2: A Self-Hosted Git Platform |
| **Group name / number** | feastLabs |
| **Group members** | Osman Yahya Akıncı (150230106), Abdullah Akcan (150220051), Bilge Bostanbaşı (150230081), Ceyda Akın (150220096), Zarif Beste Süner (150220085) |
| **Instructor** | Tolga Ovatman, Ayşe Tosun Kühn |
| **Submission date** | 2026-11-29 |
| **Document version** | 2.0 (draft) |

## Change Log

| Version | Date | Author(s) | Section(s) affected | Change type | Description of change |
|---|---|---|---|---|---|
| 0.1 | 2026-11-02 | O. Y. Akıncı | All | Added | First Requirements Specification (WBS-18.4). |
| 0.2 | 2026-11-04 | B. Bostanbaşı | 2.1, 3 | Added | Dash requirements. |
| 0.3 | 2026-11-08 | C. Akın, A. Akcan, B. Bostanbaşı | 2, 3 | Added, updated | Platform and Backup requirements; Git core corrections; review fixes. |
| 1.1 | 2026-11-22 | B. Bostanbaşı | 1–3 | Updated | Shortened after review; "The system shall … when …" wording. |
| 2.0 | 2026-11-29 | All members (editor: Z. B. Süner) | All | Added, updated | Sections 4 and 5 added. Requirements and use cases shortened and merged; design details moved to the Software Design Report. Built behavior added: jobs get the commit's files and one job can be retried (FR-55, FR-60); large and LFS files (FR-30); a source changed since review is not merged (UC-18). |

---

## 1. Introduction

**git2** is an open-source Git platform that an organization installs on its own servers with one command. Go microservices sit behind one HTTPS gateway, with two planes: **Dash** for developers (repositories, merge requests, issues, CI/CD) and **Admin** for administrators (users, SSO, runners, settings, backups). An encrypted backup restores the whole instance on a new server, and a Python CLI and a local MCP server serve developers and AI agents.

This Requirements Analysis Report (WBS-18.5) extends the Requirements Specification (WBS-18.4, version 1.1). Sections 2 and 3 give the requirements and use cases, Section 4 the user interface model, and Section 5 the data model, data formats and data flow diagrams.

**Priorities (MoSCoW):** **Must**: in the Plan baseline. **Should**: completes a feature; can be cut by change request (R-16). **Could**: optional (WBS-5.3, 6.2, 10.6). **Won't**: SaaS, billing, HA storage, registries, wikis, built-in AI, Windows/macOS runners, mobile apps.

**Terms:** **Instance**: one installation. **MR**: merge request. **Pipeline**: one `.git2-ci.yml` run, made of **stages** of **jobs**. **Runner**: a git2-runner process. **PAT**: personal access token. **Snapshot**: one encrypted full backup. **Operator**: a person with shell access to the host.

---

## 2. System Requirements

### 2.1 Functional Requirements

| Requirement ID | Related task ID(s) | Related deliverable ID(s) | Functional requirement (natural language) | Priority | Verification / acceptance condition |
|---|---|---|---|---|---|
| FR-01 | T-01 | D-01 | All functions shall be a REST API under `/api`, described by one OpenAPI 3 spec. | Must | Contract tests match the spec. |
| FR-02 | T-01 | D-01 | The gateway shall be the only published port, with TLS, routing the API, Git and both UIs. | Must | One HTTPS endpoint; no other port. |
| FR-03 | T-01, T-02 | D-01 | The gateway shall refuse requests without a valid token or PAT, except sign-in, setup and health. | Must | Missing or bad tokens refused. |
| FR-04 | T-01 | D-01 | A ref-changing push shall write one `repo.pushed` event, delivered at least once. | Must | One event per push; none when refused. |
| FR-05 | T-01 | D-01 | The gateway shall rate-limit each user or client IP, and failed Git sign-ins. | Must | Over-limit requests refused. |
| FR-07 | T-01, T-11 | D-01, D-03 | Each service shall report its health and that of its databases, shown on an Admin page. | Must | A stopped service shows unhealthy. |
| FR-08 | T-02 | D-01, D-02, D-03 | One sign-in shall open Dash and Admin (administrators only), without revealing which emails exist. | Must | One sign-in opens both; non-admins refused. |
| FR-10 | T-02 | D-01 | Refresh shall rotate the token pair; replaying a used refresh token ends the session. | Must | A replay ends the session. |
| FR-11 | T-02 | D-01, D-02, D-03 | Sign-out shall end the session at once, and expired or revoked tokens shall be refused everywhere. | Must | The old token is refused. |
| FR-14 | T-03 | D-01, D-03 | The system shall create, edit, disable and re-enable accounts when an admin requests it; disabled accounts are refused. | Must | A disabled user is refused everywhere. |
| FR-15 | T-03 | D-01, D-03 | The system shall create and update organizations, teams and Read/Write/Maintain roles when an admin requests it. | Must | Admin E2E reads them back. |
| FR-16 | T-03 | D-01 | The server shall check permissions on every call; unreadable repositories look missing. | Must | Role matrix per endpoint. |
| FR-17 | T-03 | D-01, D-03 | The system shall issue a scoped PAT (read-only or read-write) when a user requests one, and show it once. | Must | Read-only cannot write. |
| FR-18 | T-03 | D-01, D-03 | The system shall list a user's PATs and revoke one at once when the user requests it. | Must | A revoked token fails. |
| FR-19 | T-03 | D-01, D-03 | The system shall add, list and delete a user's SSH keys, with fingerprints, when the user requests it. | Must | Bad and duplicate keys refused. |
| FR-20 | T-03 | D-01, D-03 | There shall be no self-registration; accounts come from admins, the wizard, or OIDC/LDAP. | Must | No public sign-up. |
| FR-21 | T-04 | D-01, D-03 | The system shall save the OIDC settings when an admin submits them and the provider answers. | Must | A wrong issuer is refused. |
| FR-22 | T-04 | D-01, D-02, D-03 | OIDC sign-in shall create an account or link one with the same verified email. | Must | Create, reuse, link. |
| FR-23 | T-04 | D-01, D-03 | The system shall save and test the LDAP settings when an admin submits them. | Must | A directory user signs in. |
| FR-24 | T-04 | D-01, D-03 | LDAP groups shall map to teams, synced at each sign-in. | Must | A group change updates teams. |
| FR-25 | T-05 | D-01, D-02 | The system shall create a repository (default branch `main`) when a user requests it, with a name unique per owner (1–100 letters, digits, `.`, `_`, `-`). | Must | Duplicate and invalid names refused. |
| FR-26 | T-05 | D-01, D-02 | The system shall delete a repository when a Maintain user types its name; the name is free at once. | Must | The name is reusable. |
| FR-27 | T-05, T-03 | D-01 | The system shall serve `git` over HTTPS when the client signs in with username and PAT: fetch with Read, push with Write. | Must | Real `git` tests (M1). |
| FR-29 | T-05 | D-01 | The system shall serve `git` over SSH when the client uses a registered key (FR-19). | Could (optional, WBS-5.3) | An unknown key fails. |
| FR-30 | T-06 | D-02 | Files shall be browsable per branch or tag (each listed with its latest commit), with highlighting and line links. Binary files get a download link, large files show their start, LFS files their pointer. | Must | E2E with binary, large and LFS files. |
| FR-97 | T-06 | D-02 | One owner's readable repositories shall list by name, page by page. | Must | Unreadable ones are not listed. |
| FR-98 | T-06 | D-02 | Empty repositories shall show the clone URL and first-push commands. | Should | The tree shows after a push. |
| FR-31 | T-06 | D-02 | History and commit diffs shall show per branch, directory or file. | Must | Matches `git log`. |
| FR-33 | T-06 | D-02 | Default-branch text search shall return matching lines. | Could (optional, WBS-6.2) | Matches `git grep`. |
| FR-34 | T-07 | D-01, D-02 | The system shall save protected-branch push, merge and approval rules when a Maintain user sets them. | Must | Rules read back. |
| FR-35 | T-07 | D-01 | Disallowed pushes, force-pushes and deletions of protected branches shall be refused. | Must | The branch is unchanged. |
| FR-36 | T-07, T-08 | D-01, D-02 | Protected-branch merges shall need an allowed user and enough approvals. | Must | Refused until approved. |
| FR-37 | T-07 | D-01 | Git LFS shall work over HTTPS with Git permissions, without locking. | Must | A read-only user cannot upload. |
| FR-38 | T-08 | D-01, D-02 | The system shall open, close and reopen MRs (`!n`) when a Write user requests it, and list them by state. | Must | E2E. |
| FR-39 | T-08 | D-01, D-02 | MR commits and diff shall update on source pushes. | Must | E2E. |
| FR-40 | T-08 | D-01, D-02 | The system shall save line, general and reply comments when a Read user posts them; changed lines mark comments outdated. | Must | Comments survive a reload. |
| FR-41 | T-08 | D-01, D-02 | The system shall record an approval or its withdrawal when a Write user gives it, and show the approvers. | Must | E2E (M2). |
| FR-42 | T-08 | D-01, D-02 | Merges shall use merge commit, squash or fast-forward. | Must | History matches `git log`. |
| FR-43 | T-08 | D-01, D-02 | Conflicts and impossible fast-forwards shall be detected; a blocked merge shows its reason. | Must | The target is unchanged. |
| FR-45 | T-09 | D-01, D-02 | The system shall create issues (`#n`) and comments when a Read user submits them; authors and Write users close them. | Must | E2E. |
| FR-46 | T-09 | D-01, D-02 | The system shall set labels, milestones and assignees when a Write user changes them, keeping a history. | Must | Each change is listed. |
| FR-47 | T-09 | D-01, D-02 | Issue filters shall persist in the URL. | Should | A copied URL shows the same list. |
| FR-48 | T-09 | D-01, D-02 | An `@username` mention shall notify that user once. | Must | Unknown names notify nobody. |
| FR-49 | T-09 | D-01, D-02 | Unread counters and the notification list shall update live; notifications can be marked read. | Must | Updates without a reload. |
| FR-50 | T-10 | D-04 | Pipelines shall come from `.git2-ci.yml`, with a published JSON schema. | Must | Bad files fail. |
| FR-51 | T-10, T-01 | D-04 | The system shall create one pipeline per created or updated ref that has `.git2-ci.yml` when a push arrives. | Must | A repeated event creates none. |
| FR-52 | T-10 | D-04, D-02 | An invalid file shall fail the pipeline, showing why. | Must | The error is visible. |
| FR-53 | T-10 | D-04 | Stages shall run in order, jobs in parallel; a failure skips later stages. | Must | Three-stage test (M3). |
| FR-54 | T-10, T-11 | D-04 | Each job shall run once on a matching unpaused runner, surviving restarts. | Must | A restart loses no job. |
| FR-55 | T-10 | D-04 | Each job shall run in a fresh, unprivileged, limited container with the commit's files, removed afterwards. | Must | No container remains. |
| FR-56 | T-10 | D-04, D-02 | Job logs shall stream live and be stored. | Must | The stored log is identical. |
| FR-57 | T-10 | D-04, D-02 | Artifacts shall be stored and downloadable by Read users. | Must | Checksums match. |
| FR-58 | T-10 | D-02 | Dash shall show pipeline lists, stage graphs and jobs. | Must | E2E (M3). |
| FR-59 | T-10, T-08 | D-02 | MRs shall show the latest pipeline status and warn at merge if it failed. | Must | E2E. |
| FR-60 | T-10 | D-04, D-02 | The system shall cancel or retry a pipeline, or retry one job, when a Write user requests it. | Must | Tests per action. |
| FR-61 | T-10 | D-04 | Failed jobs shall show their reason, such as a failed script, a timeout or a lost runner. | Should | One test per reason. |
| FR-62 | T-10 | D-04, D-02, D-03 | The system shall store a secret CI variable when a Maintain user (repository) or admin (instance) defines it: write-only, encrypted, given to jobs. | Should | Not readable back. |
| FR-63 | T-10 | D-04 | Declared caches shall restore per branch. | Could (optional, WBS-10.6) | A second run finds it. |
| FR-64 | T-11 | D-03 | A setup wizard shall create the first admin, then disappear. | Must | It then shows sign-in. |
| FR-65 | T-11 | D-03 | The system shall save instance, sign-in, runner and backup schedule settings when an admin edits them. | Must | The change is audited. |
| FR-66 | T-11, T-10 | D-03, D-04 | The system shall issue a one-time expiring runner token when an admin requests one. | Must | Reused or expired: refused. |
| FR-67 | T-11, T-10 | D-03, D-04 | The system shall list runners (online, offline, paused) and pause, resume or remove one when an admin requests it. | Must | A paused runner gets no job. |
| FR-68 | T-11 | D-03 | Every admin action shall be audited (actor, action, time, object), unchangeable and searchable. | Must | No edit or delete path. |
| FR-70 | T-12 | D-05 | Snapshots shall hold all data, repositories, LFS objects, settings and secrets, captured consistently in one encrypted archive with checksums. | Must | Consistent after concurrent pushes. |
| FR-72 | T-12 | D-05 | Snapshots shall go to S3-compatible storage or local disk. | Must | Both tested. |
| FR-73 | T-12 | D-05, D-03 | Snapshots shall run nightly by default and on demand. | Must | Both observed. |
| FR-74 | T-12 | D-05, D-03 | Backup runs shall be logged with errors shown. | Should | A failure is shown. |
| FR-100 | T-12 | D-05, D-03 | Retention shall keep a set number of the newest snapshots; deletions are audited. | Should | The oldest is deleted. |
| FR-75 | T-12 | D-05, D-06 | `git2ctl restore`, given a snapshot and the private key, shall restore everything on a fresh server. | Must | Weekly restore test (M4). |
| FR-76 | T-12 | D-05, D-06 | Restore shall verify checksums and the key before writing anything. | Must | Damaged input stops early. |
| FR-77 | T-13 | D-06 | `git2ctl install` shall deploy with Compose until health checks pass. | Must | Timed clean install. |
| FR-78 | T-13 | D-06 | `git2ctl upgrade` shall migrate and keep all data. | Must | Data intact. |
| FR-79 | T-13 | D-06 | A Helm chart shall deploy one Deployment per service. | Must | Installs on k3d. |
| FR-80 | T-13 | D-06 | Releases shall publish amd64 and arm64 images. | Must | Both listed. |
| FR-81 | T-13 | D-06 | An all-in-one image shall be published. | Should | Smoke test passes. |
| FR-82 | T-13, T-17 | D-06 | A public HTTPS reference instance shall run the latest release. | Must | Live on demo day. |
| FR-83 | T-14 | D-07 | The CLI shall install with `pipx` and sign in with a PAT. | Must | Clean install. |
| FR-84 | T-14 | D-07 | The CLI shall clone, show status, stage, commit, branch, push and pull. | Must | CLI tests. |
| FR-85 | T-14 | D-07 | The CLI shall open, list, comment on and approve MRs. | Must | CLI tests. |
| FR-86 | T-14 | D-07 | The CLI shall offer a terminal UI. | Must | TUI tests. |
| FR-87 | T-15 | D-08 | git2-mcp shall run next to the agent, configured with the URL, a PAT and an optional read-only mode. | Must | Works in Claude Code. |
| FR-88 | T-15 | D-08 | git2-mcp shall offer tools for repositories, files, code search, issues, merge requests and pipelines. | Must | Each tool works. |
| FR-89 | T-15 | D-08 | Read-only mode shall hide and refuse the write tools. | Must | No API call is made. |
| FR-90 | T-15 | D-08 | API refusals shall become tool errors. | Should | A revoked token gives an error. |
| FR-91 | T-16 | D-09, D-01 | The gateway shall serve API docs at `/api/docs`. | Must | Every path listed. |
| FR-92 | T-16 | D-09 | Releases shall ship an install and admin guide. | Must | An outsider installs from it. |
| FR-93 | T-16 | D-09 | Releases shall ship a Dash user guide. | Must | Matches the UI. |
| FR-94 | T-16 | D-09 | Each repository shall have a current README and CLAUDE.md. | Must | Release checklist. |
| FR-95 | T-17 | D-01, D-02, D-04 | The full developer flow shall work end to end. | Must | E2E passes. |
| FR-96 | T-17 | D-03, D-04, D-06 | The full admin flow shall work on a fresh install. | Must | Admin E2E passes. |

**Functional requirement notes:**

- **Task coverage.** T-01–T-17 each have an FR; T-18 has no system behavior.
- **Roles.** Read, Write, Maintain and an administrator flag (Section 3.1). Organization roles apply to all its repositories. Repositories belong to a user or an organization, and MRs stay within one repository (no forks).
- **Optional and reducible scope.** FR-29, FR-33 and FR-63 are optional. Under R-16, FR-42 may drop to one strategy and the health page of FR-07 to a minimal one, through a new document version.
- **Merged in version 2.0:** FR-12 into FR-11, FR-13 into FR-08, FR-28 into FR-27, FR-32 into FR-30, FR-44 into FR-38, FR-69 into FR-07, FR-71 into FR-70. FR-06 (caching), FR-09 (session storage) and FR-99 (header handling) are design decisions and move to the Software Design Report.

### 2.2 Non-functional Requirements

| Requirement ID | Quality attribute | Non-functional requirement (natural language) | Applies to | Verification / measurement |
|---|---|---|---|---|
| NFR-01 | Security (access control) | Every endpoint outside FR-03 requires authentication and a server-side permission check. | Whole system; FR-03, FR-16 | Allow/deny tests per endpoint. |
| NFR-02 | Security (credentials) | Passwords are stored only as salted slow hashes. | auth-svc; FR-08, FR-14 | Unit tests. |
| NFR-03 | Security (tokens) | Access tokens are signed and expire; other tokens are stored hashed. | auth-svc, ci-svc; FR-11, FR-17, FR-66 | Tampering tests. |
| NFR-04 | Security (transport) | External traffic uses TLS; plain HTTP only on loopback. | Gateway, git2ctl; FR-02, FR-77 | HTTP refused. |
| NFR-05 | Security (backups) | Snapshots are encrypted before they leave the server, and the private key is never stored with them. | backup-svc; FR-70, FR-75 | Keyless open fails. |
| NFR-06 | Security (CI secrets) | CI secrets are encrypted with a key kept outside the database. | ci-svc; FR-62 | The database holds ciphertext. |
| NFR-07 | Security (CI isolation) | Jobs run unprivileged and limited, one container each, on a separate host. | git2-runner; FR-55 | Container inspection. |
| NFR-09 | Security (standard) | The system passes OWASP ASVS Level 1 V2, V3 and V4. | Whole system | W9 checklist. |
| NFR-10 | Privacy / data sovereignty | Data stays on customer infrastructure; no telemetry. | Whole system | Egress capture. |
| NFR-11 | Performance (API) | Page API p95 is below 300 ms on the demo VM. | dash-api, admin-api, auth-svc, gateway | W8 load test. |
| NFR-12 | Performance (Git) | A 100 MB HTTPS clone takes under 2× plain `git http-backend`. | git-svc; FR-27 | W8 benchmark. |
| NFR-13 | Performance (CI start) | A queued job starts on an idle runner within 5 s. | ci-svc, git2-runner; FR-54 | Log timestamps. |
| NFR-14 | Performance (live logs) | A log line reaches the browser within 2 s. | ci-svc, dash-web; FR-56 | Log timestamps. |
| NFR-15 | Usability (installation) | `git2ctl install` finishes within 10 minutes on a clean host. | git2ctl; FR-77 | Timed install. |
| NFR-16 | Usability (learnability) | A new user opens a first merge request within 10 minutes unaided. | UT-01; FR-25, FR-27, FR-38 | Test with 3 outsiders. |
| NFR-17 | Usability (consistency) | Dash and Admin look alike and share one sign-in page. | dash-web, admin-web; FR-08 | Review; E2E. |
| NFR-18 | Accessibility | Main pages are keyboard-usable, meet WCAG 2.1 AA and score at least 90 in Lighthouse. | dash-web, admin-web | Lighthouse. |
| NFR-19 | Reliability (restart) | Every service recovers from a crash unaided. | Whole system | Kill test. |
| NFR-20 | Reliability (events) | Events are delivered at least once, to consumers that ignore repeats. | Event services; FR-04, FR-51 | Duplicate-delivery tests. |
| NFR-21 | Reliability (Redis) | Losing Redis loses no durable data, and jobs resume. | Whole system; FR-54 | Redis kill test. |
| NFR-22 | Reliability (fault signalling) | Database or Redis faults are reported as server errors, never as sign-in failures. | All services | Unit tests. |
| NFR-23 | Recoverability | Restore reproduces the snapshot, except sessions. | backup-svc, git2ctl; FR-75 | Weekly restore test. |
| NFR-24 | Portability (architecture) | All images run on amd64 and arm64. | All images; FR-80 | arm64 smoke test. |
| NFR-25 | Portability (platform) | git2 runs on Compose and Kubernetes. | Deployment; FR-77, FR-79 | Both installs. |
| NFR-26 | Portability (storage) | Backups and artifacts work with any S3-compatible bucket and with local disk. | backup-svc, ci-svc; FR-57, FR-72 | Bucket and disk tests. |
| NFR-27 | Compatibility | Unmodified `git`, `git-lfs` and MCP agents work; runners are Linux only. | git-svc, git2-mcp, git2-runner | Client tests. |
| NFR-28 | Maintainability (contracts) | APIs are contract-first and approved by their owners. | Whole system; FR-01 | Contract checks. |
| NFR-29 | Maintainability (tests) | Each Go service has at least 60% test coverage by W8. | Go services | CI coverage. |
| NFR-32 | Observability | Services export traces and metrics, with dashboards. | Whole system | Integration instance. |
| NFR-33 | Openness / licensing | Source is public under an OSI-approved license. | All repositories | LICENSE at v1.0.0. |
| NFR-35 | Security (containers) | Every git2 container runs without root and with a read-only file system. | All images; FR-77, FR-80 | Smoke test. |

**Non-functional requirement notes / assumptions:**

- **Definitions.** Demo VM: 4 vCPU, 8 GB, 20 users, 50 repositories. Main pages: sign-in, repositories, file, merge request, pipeline, issues, Admin users, health. Clean host: a Docker VM without git2 data.
- Only the thresholds of NFR-11–NFR-18 and NFR-29 are agreed.
- **Exception to NFR-09:** during a Redis outage, a revoked token can keep working for up to 15 minutes.
- **Moved in version 2.0** to the Software Design Report, as process rules or design constraints: NFR-08 (no committed secrets), NFR-30 (pull request checks), NFR-31 (one schema per service) and NFR-34 (technology stack).

---

## 3. Use Cases

### 3.1 User Types

| User type ID | User type / actor | Description and responsibilities | Goals / typical actions | Related requirement ID(s) |
|---|---|---|---|---|
| UT-01 | Software developer | Read or Write role. | Code, merge requests, issues, pipelines. | FR-08–FR-11, FR-17–FR-19, FR-25–FR-60, FR-83–FR-86, FR-97, FR-98 |
| UT-02 | Team lead / code reviewer | Usually Maintain role. | Review, merge, protect, plan. | FR-26, FR-34–FR-36, FR-40–FR-47, FR-59–FR-62 |
| UT-03 | Instance administrator (IT) | Administrator flag; uses Admin. | Users, SSO, runners, backups, audit. | FR-14–FR-24, FR-62, FR-64–FR-74, FR-100 |
| UT-04 | Platform operator | Host shell; keeps the backup key. | Install, upgrade, restore. | FR-75–FR-82, FR-92 |
| UT-05 | AI coding agent (external) | MCP client acting as its PAT owner. | Code, issues, merge requests, pipelines. | FR-16, FR-17, FR-87–FR-90 |
| UT-06 | Identity provider (external system) | OIDC or LDAP. | Authenticate; supply groups. | FR-21–FR-24 |
| UT-07 | CI runner (git2-runner) | Separate Docker host, runner token. | Run jobs, report results. | FR-54–FR-57, FR-61, FR-66, FR-67 |
| UT-08 | Object storage (external system) | Bucket or disk. | Store snapshots, artifacts. | FR-57, FR-70, FR-72, FR-75 |
| UT-09 | Backup schedule (time) | backup-svc timer. | Start backups. | FR-73 |

**Access or role distinctions:** Only administrators use Admin; the first comes from the wizard (FR-64). Repository roles come directly or through a team, and an organization's roles cover all its repositories:

| Action | Read | Write | Maintain |
|---|:-:|:-:|:-:|
| Browse, clone, fetch, download artifacts, view pipelines | ✓ | ✓ | ✓ |
| Create issues; comment | ✓ | ✓ | ✓ |
| Push unprotected branches; open and approve merge requests; set labels, milestones, assignees; cancel and retry pipelines | | ✓ | ✓ |
| Merge into unprotected branches | | ✓ | ✓ |
| Protect branches; manage CI secrets; delete the repository; create organization repositories | | | ✓ |
| Push or merge into a protected branch | as the branch rules allow (FR-34–FR-36) | | |

UT-04 needs no git2 role, UT-05 is limited by its token's scopes (FR-89), and UT-07 cannot call the user API.

### 3.2 User Scenarios

#### Personas

P-01–P-03 work at a fictional bank.

| Persona ID | Name | User type | Background | Goals and concerns |
|---|---|---|---|---|
| P-01 | Deniz | UT-01 | Bank backend developer. | Ship without IT. |
| P-02 | Selin | UT-02 | Team lead owning `main`. | Releasable `main`. |
| P-03 | Murat | UT-03, UT-04 | Bank Linux administrator. | Easy install, proven restores. |
| P-04 | Kerem | UT-01 | Terminal-first developer. | No browser; scripting. |
| P-05 | Aylin | UT-04 | arm64 Kubernetes engineer. | Helm, in-house data. |

#### Scenario Narratives

**SC-01: Installing git2**  
**Persona:** P-03: Murat  
**Related requirements:** FR-02, FR-07, FR-64, FR-65, FR-77, FR-92

`git2ctl install` brings git2 up in about eight minutes, and the wizard creates the first administrator.

**SC-02: Connecting the directory**  
**Persona:** P-03: Murat  
**Related requirements:** FR-15, FR-21–FR-24, FR-66–FR-68, FR-96

Murat connects LDAP and OIDC, maps `payments-dev` to a team and registers a runner, all audited.

**SC-03: First push**  
**Persona:** P-01: Deniz  
**Related requirements:** FR-08, FR-17, FR-25, FR-27, FR-30, FR-31, FR-93, FR-97, FR-98

Deniz signs in through LDAP, pushes to a new repository with a PAT and browses the code.

**SC-04: A pipeline on every push**  
**Persona:** P-01: Deniz  
**Related requirements:** FR-04, FR-50–FR-58, FR-61, FR-62

A push starts a pipeline; a failed test skips the later stages, and after the fix Deniz downloads the artifact.

**SC-05: Reviewing and merging**  
**Persona:** P-02: Selin  
**Related requirements:** FR-36, FR-38–FR-43, FR-48, FR-59, FR-95

Selin comments inline and, once the pipeline passes and she approves, squash-merges into protected `main`.

**SC-06: Protecting `main`**  
**Persona:** P-02: Selin  
**Related requirements:** FR-34, FR-35, FR-37

Selin protects `main`, so direct and force pushes are refused; large files go through Git LFS.

**SC-07: Planning a release**  
**Persona:** P-02: Selin  
**Related requirements:** FR-45–FR-49

Selin plans `Release 2.3` with issues and mentions `@deniz`, who is notified at once.

**SC-08: Working from the terminal**  
**Persona:** P-04: Kerem  
**Related requirements:** FR-35, FR-83–FR-86

Kerem commits, pushes and reviews merge requests in the `git2` terminal UI.

**SC-09: An AI agent helps**  
**Persona:** P-01: Deniz  
**Related requirements:** FR-17, FR-33, FR-60, FR-87–FR-90

In read-only mode the agent's writes are refused; with write access it opens a merge request as Deniz.

**SC-10: Backups and restore**  
**Persona:** P-03: Murat  
**Related requirements:** FR-65, FR-70–FR-76, FR-100

Nightly backups keep 30 snapshots; after a disk loss, `git2ctl restore` brings everything back.

**SC-11: Investigating and upgrading**  
**Persona:** P-03: Murat  
**Related requirements:** FR-07, FR-67, FR-68, FR-73, FR-78

The audit log explains a paused runner; later, `git2ctl upgrade` keeps all data.

**SC-12: Installing on Kubernetes**  
**Persona:** P-05: Aylin  
**Related requirements:** FR-72, FR-79, FR-80, FR-92

Aylin installs the Helm chart on arm64 and scales only `dash-api`.

**SC-13: Automating with the API**  
**Persona:** P-04: Kerem  
**Related requirements:** FR-01, FR-03, FR-05, FR-16, FR-91

Kerem scripts twenty repositories from `/api/docs`; bursts are slowed down, and a Read-only colleague is refused.

#### User Stories Linked to the Project Plan

| Scenario ID | Project Plan WBS activity ID | User story | Related requirement ID(s) |
|---|---|---|---|
| SC-13 | WBS-1.1 | **US-01**: As a client developer, I want an OpenAPI 3 contract so that I can generate clients. | FR-01 |
| SC-01 | WBS-1.2 | **US-02**: As a user, I want one HTTPS address so that traffic is encrypted. | FR-02, FR-03 |
| SC-04 | WBS-1.3 | **US-03**: As a developer, I want one pipeline for each branch or tag I push so that none is skipped. | FR-04, FR-51 |
| SC-13 | WBS-1.4 | **US-04**: As an administrator, I want rate limits so that one script cannot slow git2. | FR-05 |
| SC-03 | WBS-2.1 | **US-05**: As a developer, I want safe sessions so that stolen refresh tokens fail. | FR-08, FR-10, FR-11 |
| SC-01 | WBS-2.2 | **US-06**: As an administrator, I want one sign-in page so that it covers both planes. | FR-08, FR-11 |
| SC-02 | WBS-3.1 | **US-07**: As an administrator, I want teams and roles so that access is exact. | FR-14–FR-16, FR-20 |
| SC-09 | WBS-3.2 | **US-08**: As a developer, I want scoped tokens and SSH keys so that I can revoke tool access. | FR-17–FR-19 |
| SC-02 | WBS-4.1 | **US-09**: As an administrator, I want OIDC so that no extra password exists. | FR-21, FR-22 |
| SC-02 | WBS-4.2 | **US-10**: As an administrator, I want LDAP group mapping so that access follows the directory. | FR-23, FR-24 |
| SC-03 | WBS-5.1 | **US-11**: As a developer, I want self-service repositories so that I skip IT. | FR-25, FR-26 |
| SC-03 | WBS-5.2 | **US-12**: As a developer, I want Git over HTTPS so that I keep my tools. | FR-27 |
| SC-03 | WBS-5.3 | **US-13** *(optional)*: As a developer, I want Git over SSH so that I need no token. | FR-29 |
| SC-03 | WBS-6.1 | **US-14**: As a developer, I want code browsing so that I need not clone. | FR-30, FR-31, FR-97, FR-98 |
| SC-09 | WBS-6.2 | **US-15** *(optional)*: As a developer, I want code search so that I find definitions. | FR-33 |
| SC-06 | WBS-7.1 | **US-16**: As a team lead, I want protected `main` and LFS so that history stays clean. | FR-34–FR-37 |
| SC-05 | WBS-8.1 | **US-17**: As a reviewer, I want merge strategies and conflict checks so that history looks as agreed. | FR-39, FR-42, FR-43 |
| SC-05 | WBS-8.2 | **US-18**: As a developer, I want reviewable merge requests so that changes get approved. | FR-38, FR-40, FR-41 |
| SC-07 | WBS-9.1 | **US-19**: As a team lead, I want issues and milestones so that we plan beside code. | FR-45–FR-49 |
| SC-04 | WBS-10.1 | **US-20**: As a developer, I want a CI JSON schema so that my editor catches mistakes. | FR-50, FR-52 |
| SC-04 | WBS-10.2 | **US-21**: As an administrator, I want unprivileged job containers so that builds stay isolated. | FR-55 |
| SC-04 | WBS-10.3 | **US-22**: As a developer, I want pipelines on push so that every commit is tested. | FR-51, FR-53, FR-54, FR-61, FR-62 |
| SC-04 | WBS-10.4 | **US-23**: As a developer, I want live logs and artifacts so that I see failures early. | FR-56, FR-57 |
| SC-05 | WBS-10.5 | **US-24**: As a reviewer, I want pipeline status on merge requests so that I merge passing changes. | FR-58–FR-60 |
| SC-04 | WBS-10.6 | **US-25** *(optional)*: As a developer, I want caches so that pipelines run faster. | FR-63 |
| SC-01 | WBS-11.1 | **US-26**: As an administrator, I want a setup wizard so that I edit no files. | FR-64–FR-67 |
| SC-11 | WBS-11.2 | **US-27**: As an administrator, I want audit and health views so that I see changes. | FR-07, FR-68 |
| SC-10 | WBS-12.1 | **US-28**: As an administrator, I want one encrypted snapshot so that one archive rebuilds git2. | FR-70 |
| SC-10 | WBS-12.2 | **US-29**: As an administrator, I want scheduled backups so that none are forgotten. | FR-72–FR-74 |
| SC-10 | WBS-12.3 | **US-30**: As an operator, I want one-command restore so that no code is lost. | FR-75, FR-76 |
| SC-01 | WBS-13.1 | **US-31**: As an operator, I want Docker Compose so that one host suffices. | FR-77 |
| SC-01, SC-11 | WBS-13.2 | **US-32**: As an operator, I want `git2ctl install`/`upgrade` so that each is one command. | FR-77, FR-78 |
| SC-12 | WBS-13.3 | **US-33**: As a platform engineer, I want a Helm chart so that I scale busy services. | FR-79 |
| SC-12 | WBS-13.4 | **US-34**: As an operator, I want multi-arch images and a live instance so that I can try git2. | FR-80–FR-82 |
| SC-08 | WBS-14.1 | **US-35**: As a terminal user, I want a Git CLI so that one tool suffices. | FR-83, FR-84 |
| SC-08 | WBS-14.2 | **US-36**: As a terminal user, I want a TUI so that I review without a browser. | FR-85, FR-86 |
| SC-09 | WBS-15.1 | **US-37**: As a developer, I want a read-only-capable MCP server so that my agent stays limited. | FR-87–FR-90 |
| SC-01 | WBS-16.1 | **US-38**: As an operator, I want an admin guide so that I work unaided. | FR-92 |
| SC-03 | WBS-16.2 | **US-39**: As a developer, I want a user guide so that I learn alone. | FR-93 |
| SC-13 | WBS-16.3 | **US-40**: As a script author, I want `/api/docs` so that docs match my version. | FR-91 |
| - | WBS-16.4 | **US-41**: As a contributor, I want README and CLAUDE.md files so that I change code correctly. | FR-94 |
| SC-05, SC-02 | WBS-17.2 | **US-42**: As an evaluator, I want integrated flows so that git2 is one product. | FR-95, FR-96 |

WBS-17.1 (integration checks), WBS-17.3 (bug bash and release) and WBS-18.1–18.8 (project management, course reports, demo day) are internal and need no user story.

### 3.3 Use Case Diagrams

Mermaid flowcharts in UML use case style. Actors are rectangles, use cases rounded boxes, and the outer box is the system. Solid arrows start at the initiating actor, plain lines link supporting actors, and dashed arrows are «include» or «extend».

#### 3.3.1 Whole-System Use Case Diagram

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Lead["UT-02 Team lead"]
    Admin["UT-03 Admin"]
    Ops["UT-04 Operator"]
    Agent["UT-05 AI agent"]
    IdP["UT-06 Identity provider (OIDC/LDAP)"]
    Runner["UT-07 CI runner"]
    Store["UT-08 Object storage"]
    Clock["UT-09 Backup schedule"]

    subgraph System["git2"]
        subgraph Access["Identity and access"]
            UC04(["UC-04: Sign in, manage tokens"])
            UC07(["UC-07: Manage users, orgs, teams"])
        end
        subgraph Platform["API and docs"]
            UC09(["UC-09: Use REST API and reference"])
        end
        subgraph Code["Repositories"]
            UC10(["UC-10: Create repository, use with Git"])
            UC12(["UC-12: Browse and search code"])
            UC14(["UC-14: Protect a branch"])
        end
        subgraph Review["Review and issues"]
            UC16(["UC-16: Open and review MR"])
            UC18(["UC-18: Merge MR"])
            UC19(["UC-19: Issues and notifications"])
        end
        subgraph CICD["CI/CD"]
            UC21(["UC-21: Run and follow pipeline"])
        end
        subgraph AdminPlane["Admin plane"]
            UC03(["UC-03: Set up and administer instance"])
        end
        subgraph Operations["Server operations"]
            UC01(["UC-01: Install and upgrade git2"])
            UC25(["UC-25: Back up and restore"])
        end
        subgraph Clients["Terminal and AI clients"]
            UC27(["UC-27: Use git2 CLI"])
            UC28(["UC-28: Use git2 via MCP"])
        end
    end

    Dev --> UC04 & UC09 & UC10 & UC12 & UC16 & UC19 & UC21 & UC27
    Lead --> UC04 & UC10 & UC14 & UC16 & UC18 & UC19
    Admin --> UC04 & UC03 & UC07 & UC25
    Ops --> UC01 & UC25
    Agent --> UC28 & UC09
    UC03 --- IdP
    UC04 --- IdP
    UC21 --- Runner
    UC03 --- Runner
    UC21 --- Store
    UC25 --- Store
    Clock --> UC25
    Access ~~~ Code ~~~ CICD
    Platform ~~~ Review ~~~ Clients
    Operations ~~~ AdminPlane
```

**Notes:** UT-01 and UT-02 work in Dash, the CLI (UC-27) or Git (UC-10); UT-03 in Admin; UT-04 on the host; UT-05 through git2-mcp. UT-06–UT-09 support. Relationships are shown in 3.3.2–3.3.12, and the use cases of each task in 3.4.1.

#### 3.3.2 Functionality-Specific Use Case Diagram: Identity and Access Management

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Admin["UT-03 Admin"]
    IdP["UT-06 Identity provider (OIDC/LDAP)"]

    subgraph System["git2: auth-svc, admin-api, admin-web"]
        UC04(["UC-04: Sign in, manage tokens"])
        UC07(["UC-07: Manage users, orgs, teams"])
        UC03(["UC-03: Set up and administer instance"])
        SSO(["Sign in with SSO/LDAP (FR-22, FR-23)"])
        Tokens(["Manage PATs and SSH keys (FR-17–FR-19)"])
        Sync(["Sync teams from LDAP groups (FR-24)"])
        Audit(["Write audit entry (FR-68)"])
    end

    Dev --> UC04
    Admin --> UC04 & UC07 & UC03
    SSO -.->|«extend»| UC04
    Tokens -.->|«extend»| UC04
    SSO -.->|«include»| Sync
    UC07 -.->|«include»| Audit
    UC03 -.->|«include»| Audit
    UC03 --- IdP
    SSO --- IdP
```

**Functionality covered:** T-02, T-03, T-04 / FR-08–FR-24 / UC-03, UC-04, UC-07  
**Diagram notes:** SSO or LDAP sign-in extends UC-04 once an administrator connects a provider (UC-03); tokens and keys are self-service.

#### 3.3.3 Functionality-Specific Use Case Diagram: Service Foundation, API Gateway and Documentation

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Agent["UT-05 AI agent"]

    subgraph System["git2: gateway, contracts, docs"]
        UC09(["UC-09: Use REST API and reference"])
        Docs(["Read API reference and guides (FR-91–FR-94)"])
        Limit(["Check rate limit (FR-05)"])
        Token(["Validate token (FR-03, FR-11)"])
        Perm(["Check permission (FR-16)"])
    end

    Dev --> UC09
    Agent --> UC09
    UC09 -.->|«include»| Docs
    UC09 -.->|«include»| Limit
    UC09 -.->|«include»| Token
    UC09 -.->|«include»| Perm
```

**Functionality covered:** T-01, T-16 / FR-01–FR-07, FR-91–FR-94 / UC-09  
**Diagram notes:** The CLI and git2-mcp also use UC-09; the push event (FR-04) is part of UC-10 and UC-21.

#### 3.3.4 Functionality-Specific Use Case Diagram: Repository Hosting, Code Browsing, Branch Protection and Git LFS

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Lead["UT-02 Team lead"]

    subgraph System["git2: git-svc, dash-api, dash-web"]
        UC10(["UC-10: Create repository, use with Git"])
        UC12(["UC-12: Browse and search code"])
        UC14(["UC-14: Protect a branch"])
        Rules(["Check branch rules (FR-35)"])
        Event(["Record repo.pushed (FR-04)"])
        LFS(["Git LFS (FR-37)"])
        SSH(["SSH transport (optional, FR-29)"])
        Search(["Search code (optional, FR-33)"])
    end

    Dev --> UC10 & UC12
    Lead --> UC10 & UC14
    UC10 -.->|«include»| Rules
    UC10 -.->|«include»| Event
    LFS -.->|«extend»| UC10
    SSH -.->|«extend»| UC10
    Search -.->|«extend»| UC12
```

**Functionality covered:** T-05, T-06, T-07 / FR-25–FR-37 / UC-10, UC-12, UC-14  
**Diagram notes:** Every push checks the branch rules and records one `repo.pushed`; LFS and SSH extend UC-10, and search extends UC-12.

#### 3.3.5 Functionality-Specific Use Case Diagram: Merge Requests and Code Review

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Lead["UT-02 Team lead"]

    subgraph System["git2: dash-api, git-svc, dash-web"]
        UC16(["UC-16: Open and review MR"])
        UC18(["UC-18: Merge MR"])
        Diff(["Show diff and commits (FR-39)"])
        Status(["Show pipeline status (FR-59)"])
        Rules(["Check branch rules (FR-36)"])
        Mention(["Notify mentioned users (FR-48)"])
        UC21(["UC-21: Run and follow pipeline"])
    end

    Dev --> UC16
    Lead --> UC16 & UC18
    UC16 -.->|«include»| Diff
    UC16 -.->|«include»| Status
    UC18 -.->|«include»| Status
    UC18 -.->|«include»| Rules
    UC18 -.->|«include»| UC21
    Mention -.->|«extend»| UC16
```

**Functionality covered:** T-08 (with FR-36 of T-07, FR-59 of T-10) / FR-36, FR-38–FR-43, FR-59 / UC-16, UC-18  
**Diagram notes:** A merge updates the target branch, so it includes UC-21.

#### 3.3.6 Functionality-Specific Use Case Diagram: Issue Tracking and Notifications

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Lead["UT-02 Team lead"]

    subgraph System["git2: dash-api, dash-web"]
        UC19(["UC-19: Issues and notifications"])
        Labels(["Labels and milestones (FR-46)"])
        Mention(["Notify mentioned users live (FR-48, FR-49)"])
    end

    Lead --> UC19
    Dev --> UC19
    Labels -.->|«extend»| UC19
    UC19 -.->|«include»| Mention
```

**Functionality covered:** T-09 / FR-45–FR-49 / UC-19  
**Diagram notes:** Labels and milestones need the Write role.

#### 3.3.7 Functionality-Specific Use Case Diagram: CI/CD Pipelines

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Lead["UT-02 Team lead"]
    Admin["UT-03 Admin"]
    Runner["UT-07 CI runner"]
    Store["UT-08 Object storage"]

    subgraph System["git2: ci-svc, git2-runner, dash-web"]
        UC21(["UC-21: Run and follow pipeline"])
        UC03(["UC-03: Set up and administer instance"])
        Validate(["Validate .git2-ci.yml (FR-50, FR-52)"])
        RunJob(["Run job in own container (FR-55)"])
        Secrets(["Define CI secrets (FR-62)"])
        Cache(["Cache (optional, FR-63)"])
        Live(["Stream live log (FR-56)"])
        Retry(["Cancel or retry (FR-60)"])
    end

    Dev --> UC21
    Admin --> UC03 & Secrets
    Lead --> Secrets
    UC21 -.->|«include»| Validate
    UC21 -.->|«include»| RunJob
    UC21 -.->|«include»| Live
    Cache -.->|«extend»| RunJob
    Secrets -.->|«extend»| UC21
    Retry -.->|«extend»| UC21
    RunJob --- Runner
    UC03 --- Runner
    UC21 --- Store
```

**Functionality covered:** T-10, parts of T-01 and T-11 / FR-04, FR-50–FR-63, FR-66, FR-67 / UC-03, UC-21  
**Diagram notes:** Administrators register runners in UC-03; secrets and cache extend UC-21 only when defined.

#### 3.3.8 Functionality-Specific Use Case Diagram: Admin Plane

```mermaid
flowchart LR
    Admin["UT-03 Admin"]
    Runner["UT-07 CI runner"]

    subgraph System["git2: admin-api, admin-web"]
        UC03(["UC-03: Set up and administer instance"])
        Wizard(["Create first admin (FR-64)"])
        Runners(["Register and manage runners (FR-66, FR-67)"])
        Audit(["Write audit entry (FR-68)"])
        Health(["Audit log and health (FR-07)"])
    end

    Admin --> UC03
    UC03 -.->|«include»| Wizard
    UC03 -.->|«include»| Audit
    Runners -.->|«extend»| UC03
    Health -.->|«extend»| UC03
    Runners --- Runner
```

**Functionality covered:** T-11 / FR-07, FR-64–FR-68 / UC-03  
**Diagram notes:** The wizard runs only on a fresh instance; UC-07 is in 3.3.2.

#### 3.3.9 Functionality-Specific Use Case Diagram: Backup and Restore

```mermaid
flowchart LR
    Admin["UT-03 Admin"]
    Ops["UT-04 Operator"]
    Clock["UT-09 Backup schedule"]
    Store["UT-08 Object storage"]

    subgraph System["git2: backup-svc, git2ctl"]
        UC25(["UC-25: Back up and restore"])
        Snap(["Consistent snapshot (FR-70)"])
        Verify(["Verify checksums and key (FR-76)"])
    end

    Admin --> UC25
    Clock --> UC25
    Ops --> UC25
    UC25 -.->|«include»| Snap
    UC25 -.->|«include»| Verify
    UC25 --- Store
```

**Functionality covered:** T-12 / FR-70–FR-76, FR-100 / UC-25  
**Diagram notes:** The administrator schedules backups; the operator restores from the host.

#### 3.3.10 Functionality-Specific Use Case Diagram: Packaging and Deployment

```mermaid
flowchart LR
    Ops["UT-04 Operator"]

    subgraph System["git2: git2ctl, Compose, Helm, images"]
        UC01(["UC-01: Install and upgrade git2"])
        Pull(["Pull multi-arch images (FR-80)"])
        Health(["Wait for health checks (FR-07)"])
        Upgrade(["Upgrade to a newer release (FR-78)"])
        Helm(["Helm path (FR-79)"])
        AIO(["All-in-one image (FR-81)"])
    end

    Ops --> UC01
    UC01 -.->|«include»| Pull
    UC01 -.->|«include»| Health
    Upgrade -.->|«extend»| UC01
    Helm -.->|«extend»| UC01
    AIO -.->|«extend»| UC01
```

**Functionality covered:** T-13 / FR-77–FR-82 / UC-01  
**Diagram notes:** The reference instance (FR-82) uses the same flows.

#### 3.3.11 Functionality-Specific Use Case Diagram: git2 CLI

```mermaid
flowchart LR
    Dev["UT-01 Developer"]

    subgraph System["git2: CLI (Typer + Textual) and server"]
        UC27(["UC-27: Use git2 CLI"])
        Login(["Sign in with a PAT"])
        UC10(["UC-10: Create repository, use with Git"])
        UC16(["UC-16: Open and review MR"])
        TUI(["Terminal UI (FR-86)"])
    end

    Dev --> UC27
    UC27 -.->|«include»| Login
    UC27 -.->|«include»| UC10
    UC27 -.->|«include»| UC16
    TUI -.->|«extend»| UC27
```

**Functionality covered:** T-14 / FR-83–FR-86 / UC-27  
**Diagram notes:** The terminal UI opens when `git2` runs without arguments.

#### 3.3.12 Functionality-Specific Use Case Diagram: AI Agent Integration (MCP)

```mermaid
flowchart LR
    Dev["UT-01 Developer"]
    Agent["UT-05 AI agent"]

    subgraph System["git2: git2-mcp and REST API"]
        UC28(["UC-28: Use git2 via MCP"])
        UC04(["UC-04: Sign in, manage tokens"])
        UC09(["UC-09: Use REST API and reference"])
        ReadOnly(["Refuse write tools (FR-89)"])
    end

    Dev --> UC04 & UC28
    Agent --> UC28
    UC28 -.->|«include»| UC09
    ReadOnly -.->|«extend»| UC28
```

**Functionality covered:** T-15 / FR-87–FR-90 / UC-28  
**Diagram notes:** Each tool call uses the owner's scoped PAT, so normal permissions apply.

### 3.4 Use Cases

#### 3.4.1 Use Case Coverage Matrix

| Project Plan task ID | Functional requirement ID(s) | Use case ID(s) | Scenario ID(s) |
|---|---|---|---|
| T-01 | FR-01–FR-07 | UC-09, UC-10, UC-21 | SC-13, SC-04, SC-01 |
| T-02 | FR-03, FR-08–FR-11 | UC-04 | SC-03, SC-01 |
| T-03 | FR-14–FR-20 | UC-04, UC-07 | SC-02, SC-03, SC-09 |
| T-04 | FR-21–FR-24 | UC-03, UC-04 | SC-02, SC-03 |
| T-05 | FR-25–FR-29 | UC-10 | SC-03, SC-13 |
| T-06 | FR-30–FR-33, FR-97, FR-98 | UC-12 | SC-03, SC-09 |
| T-07 | FR-34–FR-37 | UC-10, UC-14, UC-18 | SC-06, SC-05 |
| T-08 | FR-36, FR-38–FR-43, FR-59 | UC-16, UC-18 | SC-05 |
| T-09 | FR-45–FR-49 | UC-19 | SC-07 |
| T-10 | FR-50–FR-63 | UC-21, UC-03 | SC-04, SC-05, SC-09 |
| T-11 | FR-07, FR-64–FR-68 | UC-03 | SC-01, SC-02, SC-11 |
| T-12 | FR-70–FR-76, FR-100 | UC-25 | SC-10 |
| T-13 | FR-77–FR-82 | UC-01 | SC-01, SC-11, SC-12 |
| T-14 | FR-83–FR-86 | UC-27 | SC-08 |
| T-15 | FR-87–FR-90 | UC-28 | SC-09 |
| T-16 | FR-91–FR-94 | UC-09, UC-01 | SC-01, SC-12, SC-13 |
| T-17 | FR-82, FR-95, FR-96 | FR-95: UC-10, UC-16, UC-18, UC-21. FR-96: UC-01, UC-03, UC-07 | SC-05, SC-02 |
| T-18 | (project management and course reports) | (none) | (none) |

- The optional FR-29, FR-33 and FR-63 extend UC-10, UC-12 and UC-21 (Section 3.3).
- **Merged in version 2.0,** one use case per user goal: UC-02 into UC-01; UC-05, UC-23 and UC-24 into UC-03; UC-06 and UC-08 into UC-04; UC-11 and UC-15 into UC-10; UC-13 into UC-12; UC-17 into UC-16; UC-20 into UC-19; UC-22 into UC-21; UC-26 into UC-25; UC-29 into UC-09. UC-30 and UC-31 are dropped: T-17 runs the use cases above end to end.

#### 3.4.2 UC-01: Install and Upgrade git2

| Field | Description |
|---|---|
| **Goal / Purpose** | git2 running on the organization's own server. |
| **Actor(s)** | UT-04 (Platform operator) |
| **Related Project Plan task(s)** | T-13, T-16 |
| **Related functional requirement(s)** | FR-77–FR-82, FR-92 |

**Pre-condition(s):** A Linux host with Docker, a DNS name and a certificate.

**Main success flow:**

1. **Operator:** Runs `git2ctl install`, following the install guide.
2. **System:** Checks the host, starts every service and prints the HTTPS address once all are healthy.
3. **Operator:** Opens the address; the setup wizard follows (UC-03).

**Alternative flows:**

- **A1: Upgrade (from step 1):** `git2ctl upgrade` moves to a newer release and keeps all data.

**Exception / error flows (if applicable):**

- **E1: Prerequisite missing (step 2):** Named; nothing installed.

**Post-condition(s):** git2 healthy within 10 minutes on a clean host; no user yet.

#### 3.4.3 UC-03: Set Up and Administer the Instance

| Field | Description |
|---|---|
| **Goal / Purpose** | Configure git2 without editing server files. |
| **Actor(s)** | UT-03 (Instance administrator); UT-06 (Identity provider); UT-07 (CI runner) |
| **Related Project Plan task(s)** | T-11, T-04, T-10 |
| **Related functional requirement(s)** | FR-07, FR-20, FR-21, FR-23, FR-24, FR-64–FR-68 |

**Pre-condition(s):** git2 installed (UC-01).

**Main success flow:**

1. **Administrator:** Creates the first administrator account in the setup wizard.
2. **Administrator:** Connects the OIDC provider and the LDAP directory, and maps directory groups to teams.
3. **Administrator:** Registers a runner with a one-time token.
4. **System:** Tests each connection, then saves and audits it.

**Alternative flows:**

- **A1: Later visits (from step 2):** Change settings, pause or remove runners, or read the audit log and health.

**Exception / error flows (if applicable):**

- **E1: Wrong settings, unreachable provider or used token (step 4):** Error shown; nothing saved.

**Post-condition(s):** One administrator, no public sign-up, every change audited.

#### 3.4.4 UC-04: Sign In and Manage Access

| Field | Description |
|---|---|
| **Goal / Purpose** | One sign-in for Dash and Admin, and revocable tokens for tools. |
| **Actor(s)** | UT-01, UT-02, UT-03 (any user); UT-06 (Identity provider) |
| **Related Project Plan task(s)** | T-02, T-03, T-04 |
| **Related functional requirement(s)** | FR-08–FR-14, FR-17–FR-19, FR-22, FR-23 |

**Pre-condition(s):** An active account, or one at the identity provider.

**Main success flow:**

1. **User:** Signs in with email and password, or through SSO or LDAP.
2. **System:** Opens the app; the other plane needs no new sign-in.
3. **User:** Creates a scoped token or adds an SSH key; the token is shown once.
4. **User:** Signs out; the session ends everywhere.

**Alternative flows:**

- **A1: Revoke (from step 3):** The token or key stops working at once.

**Exception / error flows (if applicable):**

- **E1: Wrong credentials or disabled account (step 1):** Refused with the reason.

**Post-condition(s):** Signed in once for both planes; tokens listed, never shown again.

#### 3.4.5 UC-07: Manage Users, Organizations and Teams

| Field | Description |
|---|---|
| **Goal / Purpose** | Each person reaches exactly the repositories they need. |
| **Actor(s)** | UT-03 (Instance administrator) |
| **Related Project Plan task(s)** | T-03 |
| **Related functional requirement(s)** | FR-14, FR-15, FR-16, FR-20, FR-68 |

**Pre-condition(s):** Administrator signed in.

**Main success flow:**

1. **Administrator:** Creates a user, an organization and a team, and adds the user.
2. **Administrator:** Grants the team Read, Write or Maintain.
3. **System:** Audits each change and applies it to every request.

**Alternative flows:**

- **A1: Disable a user (from step 1):** Sign-in and tokens stop at once.

**Exception / error flows (if applicable):**

- **E1: Email or username taken (step 1):** Refused; nothing created.

**Post-condition(s):** Permissions apply at once; no public sign-up.

#### 3.4.6 UC-09: Use the REST API and Its Reference

| Field | Description |
|---|---|
| **Goal / Purpose** | Programs read and change git2 data through a documented API. |
| **Actor(s)** | UT-01 (Software developer: scripts, CLI); UT-05 (AI coding agent) |
| **Related Project Plan task(s)** | T-01, T-16 |
| **Related functional requirement(s)** | FR-01–FR-07, FR-16, FR-91–FR-94 |

**Pre-condition(s):** A token (UC-04).

**Main success flow:**

1. **Developer:** Looks up an endpoint in the API reference.
2. **Client:** Sends an HTTPS request with the token.
3. **System:** Checks the token, the rate limit and the caller's role, then answers as documented.

**Alternative flows:**

- **A1: Guides (from step 1):** Install, admin and user guides, and each repository's README.

**Exception / error flows (if applicable):**

- **E1: No valid token, over the limit, or not permitted (step 3):** Refused with a documented error.

**Post-condition(s):** Every request is answered or refused as documented.

#### 3.4.7 UC-10: Create a Repository and Use It with Git

| Field | Description |
|---|---|
| **Goal / Purpose** | Repositories without asking IT; code moved with standard `git`. |
| **Actor(s)** | UT-01 (Software developer); UT-02 (Team lead) |
| **Related Project Plan task(s)** | T-05, T-07, T-01 |
| **Related functional requirement(s)** | FR-04, FR-25–FR-29, FR-35, FR-37 |

**Pre-condition(s):** Signed in, with a token (UC-04).

**Main success flow:**

1. **Developer:** Creates a repository with a valid, unused name.
2. **Developer:** Clones and pushes over HTTPS with `git`, large files through Git LFS.
3. **System:** Checks the role and the branch rules, updates the branches and records the push for CI.

**Alternative flows:**

- **A1: Delete (from step 1):** A maintainer types the name; the name is free at once.

**Exception / error flows (if applicable):**

- **E1: Invalid name, missing role or protected branch (step 1 or 3):** Refused; nothing changes.

**Post-condition(s):** The repository can be cloned; each accepted push is recorded once.

#### 3.4.8 UC-12: Browse and Search Code

| Field | Description |
|---|---|
| **Goal / Purpose** | Read files and history without cloning. |
| **Actor(s)** | UT-01 (Software developer; also UT-02) |
| **Related Project Plan task(s)** | T-06 |
| **Related functional requirement(s)** | FR-30–FR-33, FR-97, FR-98 |

**Pre-condition(s):** Read role.

**Main success flow:**

1. **Developer:** Picks a repository from the list.
2. **Developer:** Picks a branch or tag and opens a file, highlighted, with line links.
3. **Developer:** Opens the history and a commit's diff.

**Alternative flows:**

- **A1: Search, optional (from step 2):** Matching lines on the default branch.

**Exception / error flows (if applicable):**

- **E1: No Read role (step 1):** Not listed; its address shows "not found".

**Post-condition(s):** Nothing changes.

#### 3.4.9 UC-14: Protect a Branch

| Field | Description |
|---|---|
| **Goal / Purpose** | `main` changes only through allowed, reviewed merges. |
| **Actor(s)** | UT-02 (Team lead / reviewer) |
| **Related Project Plan task(s)** | T-07 |
| **Related functional requirement(s)** | FR-34, FR-35, FR-36 |

**Pre-condition(s):** Maintain role.

**Main success flow:**

1. **Team lead:** Sets push, merge and approval rules for a branch in repository settings.
2. **System:** Applies them to every push (UC-10) and merge (UC-18); force-pushes and deletion are always refused.

**Alternative flows:**

- **A1: Change or remove (from step 1):** Applies from the next push or merge.

**Exception / error flows (if applicable):**

- **E1: Not a maintainer, or no such branch (step 2):** Nothing saved.

**Post-condition(s):** The rules hold for every push and merge.

#### 3.4.10 UC-16: Open and Review a Merge Request

| Field | Description |
|---|---|
| **Goal / Purpose** | A change reviewed line by line before it is merged. |
| **Actor(s)** | UT-01 (Software developer); UT-02 (Team lead / reviewer) |
| **Related Project Plan task(s)** | T-08 |
| **Related functional requirement(s)** | FR-38–FR-41, FR-48, FR-59 |

**Pre-condition(s):** Source branch pushed (UC-10); Write role.

**Main success flow:**

1. **Developer:** Picks the source and target branches, previews the diff and opens merge request `!n`.
2. **Reviewer:** Comments on diff lines; mentioned users are notified.
3. **Developer:** Pushes a fix; the diff and pipeline status update.
4. **Reviewer:** Approves.

**Alternative flows:**

- **A1: Close or reopen (from step 1):** It moves between the open and closed lists.

**Exception / error flows (if applicable):**

- **E1: Read role only (step 4):** May comment, not approve.

**Post-condition(s):** Comments and approvals visible to every Read user.

#### 3.4.11 UC-18: Merge a Merge Request

| Field | Description |
|---|---|
| **Goal / Purpose** | Merge a reviewed change with the agreed strategy. |
| **Actor(s)** | UT-02 (Team lead / reviewer; UT-01 where branch rules allow) |
| **Related Project Plan task(s)** | T-08, T-07 |
| **Related functional requirement(s)** | FR-36, FR-42, FR-43, FR-59 |

**Pre-condition(s):** Merge request open (UC-16).

**Main success flow:**

1. **System:** Shows whether it can merge, the approvals and any failed pipeline.
2. **Team lead:** Picks merge commit, squash or fast-forward.
3. **System:** Checks the branch rules, merges and starts the target's pipeline (UC-21).

**Alternative flows:**

- **A1: Fast-forward impossible (from step 2):** Another strategy.

**Exception / error flows (if applicable):**

- **E1: Conflicts, rules not met, or source changed since the review (step 3):** Nothing merged; the reason is shown.

**Post-condition(s):** The target has the change; the merge request is merged.

#### 3.4.12 UC-19: Track Work with Issues and Notifications

| Field | Description |
|---|---|
| **Goal / Purpose** | Plan work next to the code and hear about mentions at once. |
| **Actor(s)** | UT-02 (Team lead / reviewer); UT-01 (Software developer) |
| **Related Project Plan task(s)** | T-09 |
| **Related functional requirement(s)** | FR-45–FR-49 |

**Pre-condition(s):** Read role to create and comment; Write for labels, milestones and assignees.

**Main success flow:**

1. **Team lead:** Creates an issue with labels, a milestone and an assignee.
2. **Team lead:** Comments mentioning `@deniz`.
3. **System:** Notifies Deniz at once, without a reload.
4. **Developer:** Opens the notification, filters the issues and closes the issue.

**Alternative flows:**

- **A1: Reopen (from step 4):** By the author or a Write user.

**Exception / error flows (if applicable):**

- **E1: No Write role (step 1):** Issue created without labels, milestone or assignee.

**Post-condition(s):** Issue history kept; opened notifications marked read.

#### 3.4.13 UC-21: Run and Follow a Pipeline

| Field | Description |
|---|---|
| **Goal / Purpose** | Every pushed commit built and tested in clean containers, with visible results. |
| **Actor(s)** | UT-01 (Software developer, primary); UT-07 (CI runner); UT-08 (Object storage) |
| **Related Project Plan task(s)** | T-10, T-01 |
| **Related functional requirement(s)** | FR-04, FR-50–FR-63 |

**Pre-condition(s):** `.git2-ci.yml` in the commit; a matching runner (UC-03).

**Main success flow:**

1. **Developer:** Pushes (UC-10).
2. **System:** Creates one pipeline per pushed branch or tag.
3. **Runner:** Runs each stage's jobs in fresh containers with the commit's files and secrets.
4. **Developer:** Follows the live log from **Pipelines** or the merge request, and downloads artifacts.

**Alternative flows:**

- **A1: Cancel or retry (from step 4):** A Write user stops the jobs, or runs the pipeline or one job again.

**Exception / error flows (if applicable):**

- **E1: Invalid file or failed job (step 2 or 3):** Shown with its reason; later stages skipped.

**Post-condition(s):** Results shown in Dash and in the merge request.

#### 3.4.14 UC-25: Back Up and Restore git2

| Field | Description |
|---|---|
| **Goal / Purpose** | Everything backed up to owned storage, and back on a new server with one command. |
| **Actor(s)** | UT-03 (Instance administrator); UT-09 (Backup schedule); UT-04 (Platform operator); UT-08 (Object storage) |
| **Related Project Plan task(s)** | T-12 |
| **Related functional requirement(s)** | FR-65, FR-68, FR-70–FR-76, FR-100 |

**Pre-condition(s):** Destination and public key set by the operator; private key kept off the instance.

**Main success flow:**

1. **Administrator:** Sets the schedule and retention in **Backups**.
2. **Backup schedule:** Starts a run; the system writes one encrypted, checksummed snapshot and records the result.
3. **Operator:** After losing the server, runs `git2ctl restore` with the private key on a fresh one.
4. **System:** Checks every checksum, then restores data, repositories and settings.

**Alternative flows:**

- **A1: Back up now (from step 2):** Started by the administrator; audited.

**Exception / error flows (if applicable):**

- **E1: Failed snapshot, wrong key or damaged file (step 2 or 4):** Named; older snapshots and the new server stay untouched.

**Post-condition(s):** Snapshots nobody can read without the private key; a restore matches its snapshot.

#### 3.4.15 UC-27: Work from the Terminal with the git2 CLI

| Field | Description |
|---|---|
| **Goal / Purpose** | Git work and merge requests from the terminal. |
| **Actor(s)** | UT-01 (Software developer) |
| **Related Project Plan task(s)** | T-14 |
| **Related functional requirement(s)** | FR-83–FR-86 |

**Pre-condition(s):** Python and pipx; a token (UC-04).

**Main success flow:**

1. **Developer:** Installs with pipx and signs in with the URL and token.
2. **Developer:** Clones, then stages, commits, switches branches, pushes and pulls in the terminal UI.
3. **Developer:** Opens a merge request with one command and gets its link.

**Alternative flows:**

- **A1: Review (from step 3):** Diff, pipeline, comment, approve (UC-16).

**Exception / error flows (if applicable):**

- **E1: Invalid token or refused push (any step):** The reason is shown.

**Post-condition(s):** Same result as the browser and `git`.

#### 3.4.16 UC-28: Use git2 from an AI Agent Through MCP

| Field | Description |
|---|---|
| **Goal / Purpose** | An AI agent uses git2 with only its token's access. |
| **Actor(s)** | UT-05 (AI coding agent, primary); UT-01 (Software developer) |
| **Related Project Plan task(s)** | T-15 |
| **Related functional requirement(s)** | FR-87–FR-90 |

**Pre-condition(s):** A scoped token (UC-04); an MCP client.

**Main success flow:**

1. **Developer:** Configures git2-mcp with the URL, the token and optionally read-only mode.
2. **Agent:** Calls a tool, for example `read_file`.
3. **System:** Acts as the token's owner (UC-09) and returns the result.

**Alternative flows:**

- **A1: Read-only (from step 2):** Write tools are refused.

**Exception / error flows (if applicable):**

- **E1: Refused or unreachable (step 3):** The agent gets a tool error.

**Post-condition(s):** Every change is the token owner's.

---

## 4. User Interface Model

Seven wireframes show the main workflows of both planes, in the layout of the shared UI kit. The numbered markers match the list under each screen; the sample data comes from the personas in 3.2.

Screens with a layout shown here are not drawn again. Lists (teams, runners, audit log, health, identity providers, tokens and keys, repositories, issues) use the layout of UI-03, and forms (new repository, settings) that of UI-01. Commit views and issue pages reuse the parts of UI-04 and UI-05.

| Screen ID | Screen name | User story ID(s) | Project Plan component(s) | Related requirement or use case ID(s) |
|---|---|---|---|---|
| UI-01 | First-run setup wizard | US-26 | WBS-11.1 | FR-20, FR-64, FR-65; UC-03 |
| UI-02 | Sign-in | US-05, US-06, US-09, US-10 | WBS-2.2, 4.1, 4.2 | FR-08, FR-14, FR-20, FR-22, FR-23; UC-04 |
| UI-03 | Admin: users and teams | US-07 | WBS-3.1 | FR-14–FR-16; UC-07 |
| UI-04 | Dash: repository and code browser | US-11, US-12, US-14 | WBS-5.1, 6.1 | FR-25, FR-27, FR-30, FR-31, FR-37, FR-97, FR-98; UC-10, UC-12 |
| UI-05 | Dash: merge request review | US-17, US-18, US-24 | WBS-8.1, 8.2 | FR-36, FR-38–FR-43, FR-59; UC-16, UC-18 |
| UI-06 | Dash: pipeline and live log | US-22, US-23 | WBS-10.3–10.5 | FR-53, FR-56–FR-58, FR-60; UC-21 |
| UI-07 | Admin: backups | US-28, US-29, US-30 | WBS-12.1–12.3 | FR-65, FR-72–FR-75, FR-100; UC-25 |

### 4.1 UI-01: First-Run Setup Wizard

![UI-01 First-run setup wizard](images/ui-01-setup-wizard.svg)

**Who and when.** Murat (UT-03), once, on a fresh instance (SC-01, FR-64).

1. **Steps.** Account, instance name and URL, confirmation.
2. **Setup token.** Proves control of the server.
3. **Administrator account.** Email, username, password.
4. **Error feedback.** A wrong token creates nothing.
5. **Continue.** Opens Admin, signed in.

### 4.2 UI-02: Sign-In

![UI-02 Sign-in](images/ui-02-sign-in.svg)

**Who and when.** Any signed-out user; one sign-in covers both planes (FR-08).

1. **Error banner.** Why sign-in failed.
2. **Account type.** git2 account or company directory (FR-23).
3. **Credentials.** Email or username, and password.
4. **Single sign-on.** One button per provider (FR-22).
5. **No sign-up link.** Accounts come from administrators (FR-20).

### 4.3 UI-03: Admin: Users and Teams

![UI-03 Admin users and teams](images/ui-03-admin-users.svg)

**Who and when.** Administrators manage accounts (SC-02); other lists share this layout.

1. **Admin navigation.** Every Admin screen.
2. **Search and filters.** Name, email, role, status.
3. **New user.** Creates an account (FR-14).
4. **Row actions.** Edit, disable, enable.
5. **Edit panel.** Email, role and teams (FR-15).

### 4.4 UI-04: Dash: Repository and Code Browser

![UI-04 Repository and code browser](images/ui-06-code-browser.svg)

**Who and when.** Developers read code without cloning (SC-03).

1. **Repository tabs.** Code, Commits, Merge requests, Issues, Pipelines, Settings.
2. **Branch and tag picker.** Switches the view (FR-30).
3. **Breadcrumb.** The current path.
4. **Clone URL.** For `git clone`; first-push steps when empty (FR-98).
5. **File tree.** Directories and files.
6. **File view.** Highlighted lines with links, and the history (FR-31).

### 4.5 UI-05: Dash: Merge Request Review

![UI-05 Merge request review](images/ui-07-merge-request.svg)

**Who and when.** Selin reviews and merges Deniz's change (SC-05).

1. **Header.** Title, `!n`, state, branches (FR-38).
2. **Diff.** Changed lines per file (FR-39).
3. **Comments.** Line comments and replies (FR-40).
4. **Pipeline status.** Links to UI-06 (FR-59).
5. **Approvals.** Approvers and how many are needed (FR-41).
6. **Merge.** Strategy, checks, and why merging is blocked (FR-42, FR-43).

### 4.6 UI-06: Dash: Pipeline and Live Log

![UI-06 Pipeline and live log](images/ui-09-pipeline.svg)

**Who and when.** Developers follow the pipeline their push started (SC-04).

1. **Pipeline actions.** Cancel or retry (FR-60).
2. **Stage graph.** Stages in order, jobs in parallel (FR-53, FR-58).
3. **Live log.** Lines within 2 s (FR-56, NFR-14).
4. **Artifacts.** Files a job kept (FR-57).

### 4.7 UI-07: Admin: Backups

![UI-07 Admin backups](images/ui-10-admin-backups.svg)

**Who and when.** Administrators check that backups run (SC-10); restore runs on the command line.

1. **Back up now.** Starts a snapshot (FR-73).
2. **Destination and key.** Read-only, set by the operator (FR-72).
3. **Schedule and retention.** When, and how many are kept (FR-100).
4. **Backup runs.** Results and errors (FR-74).
5. **Restore hint.** The `git2ctl restore` command (FR-75).

---

## 5. Flow Diagrams

### 5.1 General Data Model

git2 keeps its data in one PostgreSQL database with **one schema per service**. Only the owner reads or writes its schema, so links between schemas are logical foreign keys. Repositories are on disk, owned by git-svc; LFS objects, artifacts and snapshots are in the bucket (FR-72).

The diagrams use crow's-foot notation (`||` one, `o|` zero or one, `}o` zero or more) and show significant columns only. An entity is **built**, **in review** or **planned** (in the WBS activity named).

#### 5.1.1 Identity and Access (`auth_svc`)

```mermaid
erDiagram
    USERS ||--o{ TEAM_MEMBERS : "belongs to"
    TEAMS ||--o{ TEAM_MEMBERS : has
    ROLES ||--o{ USERS : "instance role"
    ROLES ||--o{ TEAM_MEMBERS : "team role"
    USERS ||--o{ USER_IDENTITIES : "signs in as"
    OIDC_PROVIDERS ||--o{ USER_IDENTITIES : issues
    USERS ||--o{ PERSONAL_ACCESS_TOKENS : owns
    USERS ||--o{ SSH_KEYS : owns
    LDAP_GROUP_MAPPINGS }o--|| TEAMS : "fills"
    USERS ||--o{ AUDIT_LOG : "acts in"

    USERS {
        uuid id PK
        text email UK
        text username UK
        text password_hash "empty for SSO-only accounts"
        bool is_active
        text role FK
        timestamptz tokens_valid_after
    }
    ROLES {
        text name PK "admin, user, maintainer, member"
        text scope "instance or team"
    }
    TEAMS {
        uuid id PK
        text name UK
        text description
    }
    TEAM_MEMBERS {
        uuid team_id PK,FK
        uuid user_id PK,FK
        text role FK "maintainer or member"
    }
    SETUP_TOKEN {
        bool singleton PK
        text token_hash
        timestamptz created_at
    }
    OIDC_PROVIDERS {
        uuid id PK
        text slug UK
        text issuer
        text client_id
        bytea client_secret_sealed
        bool enabled
    }
    USER_IDENTITIES {
        uuid provider_id PK,FK
        text subject PK
        uuid user_id FK
        text email
    }
    PERSONAL_ACCESS_TOKENS {
        uuid id PK
        uuid user_id FK
        text name "unique per user"
        bytea token_hash UK
        text_array scopes "read, write"
        timestamptz expires_at
        timestamptz last_used_at
    }
    SSH_KEYS {
        uuid id PK
        uuid user_id FK
        text title
        text fingerprint UK
        text public_key
    }
    LDAP_GROUP_MAPPINGS {
        text group_dn PK
        uuid team_id FK
    }
    AUDIT_LOG {
        uuid id PK
        uuid actor_id FK
        text action
        text object_type
        text object_id
        jsonb details
        timestamptz at
    }
```

| Entity | Status | Purpose and rules |
|---|---|---|
| `USERS` | built | Accounts, with unique email and username; disabled, never deleted (FR-14). |
| `ROLES` | built | Instance and team roles. |
| `TEAMS`, `TEAM_MEMBERS` | built | Teams and their members (FR-15). |
| `SETUP_TOKEN` | built | The wizard's one-time token (FR-64). |
| `OIDC_PROVIDERS`, `USER_IDENTITIES` | in review | Providers, and provider accounts linked to users (FR-21, FR-22). |
| `PERSONAL_ACCESS_TOKENS` | in review | Tokens and their scopes (FR-17). |
| `SSH_KEYS` | planned (WBS-3.2) | Public keys, one account each (FR-19). |
| `LDAP_GROUP_MAPPINGS` | planned (WBS-4.2) | The team an LDAP group fills (FR-24). |
| `AUDIT_LOG` | planned (WBS-11.2) | Who did what, never changed (FR-68). |

**Cardinalities.** A user has zero or more memberships, identities, tokens, keys and audit entries, each belonging to one user.

#### 5.1.2 Repositories and Collaboration (`git_svc`, `dash_api`)

```mermaid
erDiagram
    REPOSITORIES ||--o| DASH_REPOSITORIES : "access record"
    DASH_REPOSITORIES ||--o{ REPOSITORY_GRANTS : grants
    REPOSITORIES ||--o{ PROTECTED_BRANCHES : protects
    REPOSITORIES ||--o{ MERGE_REQUESTS : has
    MERGE_REQUESTS ||--o{ MR_APPROVALS : receives
    MERGE_REQUESTS ||--o{ COMMENTS : "discussed in"
    REPOSITORIES ||--o{ ISSUES : has
    ISSUES ||--o{ COMMENTS : "discussed in"
    ISSUES ||--o{ ISSUE_EVENTS : "history"
    ISSUES ||--o{ ISSUE_ASSIGNEES : "assigned to"
    ISSUES }o--o{ LABELS : "tagged"
    MILESTONES |o--o{ ISSUES : groups
    REPOSITORIES ||--o{ LABELS : defines
    REPOSITORIES ||--o{ MILESTONES : defines
    COMMENTS ||--o{ COMMENTS : "reply to"

    REPOSITORIES {
        uuid id PK
        uuid owner_id FK "auth_svc.users"
        text name "unique per owner, ignoring case"
        text default_branch
        text description
        timestamptz deleted_at
    }
    DASH_REPOSITORIES {
        uuid repo_id PK,FK "git_svc.repositories"
        text visibility "private or internal"
        timestamptz created_at
    }
    REPOSITORY_GRANTS {
        uuid id PK
        uuid repo_id FK
        uuid user_id FK "auth_svc.users; or team_id, never both"
        uuid team_id FK "auth_svc.teams"
        text level "read, write, maintain"
        uuid granted_by FK
    }
    PROTECTED_BRANCHES {
        uuid repo_id PK,FK
        text pattern PK
        text push_level
        text merge_level
        int required_approvals
    }
    MERGE_REQUESTS {
        uuid id PK
        uuid repo_id FK
        int number "unique per repository"
        text title
        text state "open, merged, closed"
        uuid author_id FK
        text source_branch
        text target_branch
        timestamptz merged_at
    }
    MR_APPROVALS {
        uuid mr_id PK,FK
        uuid user_id PK,FK
        timestamptz approved_at
    }
    COMMENTS {
        uuid id PK
        uuid mr_id FK "or issue_id"
        uuid issue_id FK
        uuid reply_to FK
        uuid author_id FK
        jsonb position "commit, file, side, line; null for general"
        bool outdated
        text body
    }
    ISSUES {
        uuid id PK
        uuid repo_id FK
        int number "unique per repository"
        text title
        text state "open or closed"
        uuid author_id FK
        uuid milestone_id FK
    }
    ISSUE_EVENTS {
        uuid id PK
        uuid issue_id FK
        uuid actor_id FK
        text kind "labeled, assigned, milestoned, closed, reopened"
        jsonb change
    }
    ISSUE_ASSIGNEES {
        uuid issue_id PK,FK
        uuid user_id PK,FK
    }
    LABELS {
        uuid id PK
        uuid repo_id FK
        text name
        text color
    }
    MILESTONES {
        uuid id PK
        uuid repo_id FK
        text title
        date due_on
        text state
    }
    NOTIFICATIONS {
        uuid id PK
        uuid user_id FK
        text reason "mention, assigned, review"
        text subject_type "issue or merge_request"
        uuid subject_id
        text source_key "unique per user"
        text url
        bool read
    }
```

| Entity | Status | Purpose and rules |
|---|---|---|
| `REPOSITORIES` | built | git-svc's record; names unique per owner among live repositories (FR-25, FR-26). |
| `DASH_REPOSITORIES`, `REPOSITORY_GRANTS` | planned (WBS-6.1) | Visibility, and the roles granted to users and teams (FR-16). |
| `PROTECTED_BRANCHES` | planned (WBS-7.1) | Rules per branch (FR-34–FR-36). |
| `MERGE_REQUESTS`, `MR_APPROVALS` | planned (WBS-8.1, 8.2) | Merge requests (`!n`) and approvals (FR-38, FR-41). |
| `COMMENTS` | planned (WBS-8.2, 9.1) | Comments and replies, optionally on a diff line (FR-40). |
| `ISSUES`, `ISSUE_EVENTS`, `ISSUE_ASSIGNEES` | planned (WBS-9.1) | Issues (`#n`), history and assignees (FR-45, FR-46). |
| `LABELS`, `MILESTONES` | planned (WBS-9.1) | Per repository; an issue has at most one milestone. |
| `NOTIFICATIONS` | planned (WBS-9.1) | One per user and event, until read (FR-48, FR-49). |

**Cardinalities.** A repository has zero or more of each entity, and each belongs to one repository; a comment belongs to one merge request or issue. All but `REPOSITORIES` are in `dash_api`.

#### 5.1.3 Pipelines, Events and Backups (`ci_svc`, outboxes, `backup_svc`)

```mermaid
erDiagram
    PIPELINES ||--o{ JOBS : contains
    JOBS ||--o{ JOB_LOG_CHUNKS : "log"
    JOBS ||--o{ ARTIFACTS : keeps
    JOBS |o--o{ JOBS : "retry of"
    RUNNERS |o--o{ JOBS : runs
    REGISTRATION_TOKENS |o--o| RUNNERS : registers
    REPOSITORIES ||--o{ PIPELINES : "built by"
    REPOSITORIES ||--o{ SECRETS : "CI secrets"
    BACKUP_RUNS |o--o| SNAPSHOTS : produces

    PIPELINES {
        uuid id PK
        uuid repository_id FK "git_svc.repositories"
        text ref
        text commit_sha
        text status
        text idempotency_key UK "one per pushed ref"
    }
    JOBS {
        uuid id PK
        uuid pipeline_id FK
        text stage
        text name
        int attempt
        uuid retry_of FK
        uuid runner_id FK
        text status
        timestamptz lease_expires_at
    }
    JOB_LOG_CHUNKS {
        uuid job_id PK,FK
        bigint offset PK
        bytea data
    }
    ARTIFACTS {
        uuid id PK
        uuid job_id FK
        text path
        text object_key "in the bucket"
        text sha256
    }
    RUNNERS {
        uuid id PK
        text name
        text_array labels
        text token_sha256 UK "hex SHA-256"
        bool paused
        timestamptz last_seen_at
    }
    REGISTRATION_TOKENS {
        uuid id PK
        text token_sha256 UK "hex SHA-256"
        timestamptz expires_at
        timestamptz used_at
        uuid runner_id FK
    }
    SECRETS {
        uuid id PK
        text scope "instance or repository"
        uuid scope_id FK
        text name
        bytea ciphertext
    }
    OUTBOX {
        bigint id PK
        uuid event_id UK
        text event_type
        jsonb payload
        timestamptz published_at
    }
    INBOX {
        uuid event_id PK
        text event_type
        jsonb payload
        timestamptz processed_at
    }
    BACKUP_RUNS {
        uuid id PK
        text trigger "schedule or user"
        text status
        text error
        timestamptz started_at
    }
    SNAPSHOTS {
        text id PK "snapshot.json in the bucket"
        text git2_version
        text archive_sha256
        bigint size_bytes
        timestamptz created_at
    }
```

| Entity | Status | Purpose and rules |
|---|---|---|
| `PIPELINES` | built | One per pushed ref with `.git2-ci.yml` (FR-51). |
| `JOBS` | built | One row per attempt (FR-60). |
| `JOB_LOG_CHUNKS` | built | A job's log, in order (FR-56). |
| `ARTIFACTS` | planned (WBS-10.4) | Kept files; content in the bucket (FR-57). |
| `RUNNERS`, `REGISTRATION_TOKENS` | built | Runners and one-time tokens (FR-66). |
| `SECRETS` | built | Encrypted CI secrets (FR-62). |
| `OUTBOX`, `INBOX` | built | Producers' outboxes; the consumer's inbox drops repeats (FR-04). Unlinked, as they carry events about any entity. |
| `SNAPSHOTS` | built (WBS-12.1) | Not a table: each snapshot's `snapshot.json` index next to its encrypted archive in the bucket (FR-70, FR-76). |
| `BACKUP_RUNS` | planned (WBS-12.2) | Scheduled and manual runs and their results (FR-73, FR-74). |

**Cardinalities.** A pipeline has zero or more jobs; a job has zero or more log chunks and artifacts and runs on zero or one runner.

### 5.2 Important Data Considerations

| Interface or data exchange | Format or mechanism | Reason for choice | Validation or compatibility constraints |
|---|---|---|---|
| Clients → public API | JSON over HTTPS (REST), OpenAPI 3.1 | Any client; generated clients (FR-01) | As the spec says |
| Service → service | gRPC, internal network only | Typed contracts, streaming | Released versions; fields only added (NFR-28) |
| Events | Outbox rows, delivered with `EventSink` | At least once, no broker (NFR-20) | Repeats dropped; any order |
| Git | Smart HTTP and the LFS batch API | Standard clients work (NFR-27) | Username and PAT |
| Runners ↔ ci-svc | gRPC over TLS, runner token | Build hosts only call out | One-time registration (FR-66) |
| Live logs | Server-sent events | One-way streaming (NFR-14) | Resumes after reconnects |
| Backups | Encrypted archive with checksums | One file restores all (FR-70) | Checked before restore (FR-76) |

**Effect on the components.** Clients only speak JSON, while gRPC stays inside. Events can repeat and arrive in any order, so every consumer is idempotent.

### 5.3 Data Flow Diagrams

Gane–Sarson notation: external entities are rectangles, processes numbered circles, data stores (D1–D6) cylinders, and data flows labelled arrows. Entities are the user types of 3.1; stores match 5.1.

#### 5.3.1 Level 0

```mermaid
flowchart LR
    DEV["UT-01/UT-02<br/>Developer, reviewer"]
    ADM["UT-03<br/>Administrator"]
    OPS["UT-04<br/>Operator"]
    AGT["UT-05<br/>AI agent, CLI"]
    IDP["UT-06<br/>Identity provider"]
    RUN["UT-07<br/>CI runner"]
    OBJ["UT-08<br/>Object storage"]
    SCH["UT-09<br/>Backup schedule"]
    G(("0<br/>git2"))

    DEV -- "credentials, Git pushes,<br/>MR, issue and comment input,<br/>token requests" --> G
    G -- "tokens, cloned and fetched commits,<br/>code and history views,<br/>MR and issue views, pipeline status,<br/>live logs, notifications" --> DEV
    ADM -- "setup data, account and team changes,<br/>SSO and LDAP settings, instance settings,<br/>runner token requests, backup settings" --> G
    G -- "admin views, audit log,<br/>health, backup runs" --> ADM
    OPS -- "install and restore commands,<br/>git2.yaml, age private key" --> G
    G -- "install and restore results" --> OPS
    AGT -- "API calls with a PAT" --> G
    G -- "JSON answers" --> AGT
    G -- "sign-in requests,<br/>LDAP binds and searches" --> IDP
    IDP -- "ID tokens,<br/>bind results and groups" --> G
    RUN -- "registration, job requests,<br/>log chunks, job results, artifacts" --> G
    G -- "runner token, job specs, secrets,<br/>commit files, cancel requests" --> RUN
    G -- "encrypted snapshots, artifacts" --> OBJ
    OBJ -- "snapshots for restore,<br/>artifacts for download" --> G
    SCH -- "backup tick" --> G
```

git2 is process 0. Developers send credentials, pushes and review input, and get tokens, clones and views; administrators send settings and get Admin views; operators install and restore; agents call the API; identity providers sign users in; runners take jobs and return logs; object storage keeps snapshots and artifacts; the schedule starts backups.

#### 5.3.2 Level 1

```mermaid
flowchart LR
    DEV["Developer, reviewer"]
    ADM["Administrator"]
    OPS["Operator"]
    AGT["AI agent, CLI"]
    IDP["Identity provider"]
    RUN["CI runner"]
    OBJ["Object storage"]
    SCH["Backup schedule"]

    P1(("1<br/>Authenticate and<br/>manage identity"))
    P2(("2<br/>Route and<br/>check requests"))
    P3(("3<br/>Host repositories<br/>and Git"))
    P4(("4<br/>Collaborate:<br/>browse, MRs, issues"))
    P5(("5<br/>Run pipelines"))
    P6(("6<br/>Administer<br/>instance"))
    P7(("7<br/>Back up and<br/>restore"))

    D1[("D1 Identity<br/>auth_svc")]
    D2[("D2 Repositories<br/>git_svc + disk")]
    D3[("D3 Collaboration<br/>dash_api")]
    D4[("D4 Pipelines<br/>ci_svc")]
    D5[("D5 Sessions and limits<br/>Redis")]
    D6[("D6 Event outboxes<br/>and inboxes")]

    DEV -- "credentials, token requests" --> P1
    P1 -- "tokens" --> DEV
    P1 <-->|"sign-in requests / ID tokens, groups"| IDP
    P1 <--> D1
    P1 <-->|"sessions, revocations"| D5

    DEV -- "API requests, Git pushes" --> P2
    AGT -- "API calls with a PAT" --> P2
    P2 -- "JSON answers" --> AGT
    P2 -- "token to check" --> P1
    P1 -- "caller identity and scopes" --> P2
    P2 -- "rate counters" --> D5
    P2 -- "Git traffic with user ID" --> P3
    P2 -- "API requests with caller" --> P4
    P2 -- "admin requests with caller" --> P6

    P3 <--> D2
    P3 -- "push events" --> D6
    P4 -- "repository create and delete,<br/>code reads, merges" --> P3
    P3 -- "trees, files, commits,<br/>diffs, merge results" --> P4
    P3 -- "cloned and fetched commits" --> DEV
    P4 <--> D3
    P4 -- "owner and team lookups" --> P1
    P1 -- "users, team memberships" --> P4
    P4 -- "views, notifications, live logs" --> DEV
    P4 -- "pipeline queries, cancel, retry,<br/>repository secrets" --> P5
    P5 -- "pipelines, jobs, live logs, artifacts" --> P4
    P5 -- "file and archive requests" --> P3
    P3 -- ".git2-ci.yml, commit archives" --> P5

    D6 -- "repo.pushed" --> P5
    P5 <--> D4
    P5 -- "pipeline events" --> D6
    D6 -- "pipeline events" --> P4
    RUN -- "registration, job requests,<br/>logs, results, artifacts" --> P5
    P5 -- "runner token, job specs, secrets,<br/>commit files, cancel requests" --> RUN
    P5 -- "artifacts" --> OBJ
    OBJ -- "artifacts for download" --> P5

    ADM -- "setup, accounts, SSO, settings" --> P2
    P6 -- "admin views, audit log, health" --> ADM
    P6 -- "account and team changes" --> P1
    P6 -- "runner tokens, pause, remove,<br/>instance secrets" --> P5
    P5 -- "runners and their health" --> P6
    P6 -- "backup settings, back up now" --> P7

    SCH -- "backup tick" --> P7
    D1 -- "database copy" --> P7
    P7 -- "restored database" --> D1
    P7 -- "bundle requests,<br/>bundles to restore" --> P3
    P3 -- "repository bundles" --> P7
    P7 -- "encrypted snapshots" --> OBJ
    OBJ -- "snapshots" --> P7
    OPS -- "install and restore commands,<br/>age private key" --> P7
    P7 -- "backup runs" --> P6
    P7 -- "restore results" --> OPS
```

| Process | Service(s) | What it does with the data |
|---|---|---|
| 1 Authenticate and manage identity | auth-svc | Signs users in and checks tokens; accounts in D1, sessions in D5. |
| 2 Route and check requests | gateway | The only entry; sends Git to 3, Dash to 4, Admin to 6. |
| 3 Host repositories and Git | git-svc | Repositories (D2), Git, code and merges; events to D6. |
| 4 Collaborate | dash-api | Pages, merge requests, issues (D3); checks access first. |
| 5 Run pipelines | ci-svc, git2-runner | Pipelines and jobs (D4) from push events. |
| 6 Administer instance | admin-api | Accounts, runners and backup settings through 1, 5 and 7. |
| 7 Back up and restore | backup-svc, `git2ctl` | Database and, through 3, repositories into one snapshot. |

**Stores and balancing.** D1–D4 are the schemas of 5.1, D2 with the repositories on disk; D5 is Redis; D6 the outboxes and inboxes. Every Level 0 flow appears on the process that handles it.

#### 5.3.3 Level 2: Process 5, Run Pipelines

```mermaid
flowchart LR
    RUN["CI runner"]
    OBJ["Object storage"]
    D6[("D6 outboxes<br/>and inboxes")]
    P3(("3 Host repositories<br/>and Git"))
    P4(("4 Collaborate"))
    P6(("6 Administer<br/>instance"))

    P51(("5.1<br/>Take push event"))
    P52(("5.2<br/>Read and check<br/>.git2-ci.yml"))
    P53(("5.3<br/>Create pipeline<br/>and jobs"))
    P54(("5.4<br/>Hand out jobs"))
    P55(("5.5<br/>Collect logs<br/>and results"))
    P56(("5.6<br/>Manage runners<br/>and secrets"))
    P57(("5.7<br/>Serve pipelines<br/>and logs"))

    D4p[("D4 pipelines, jobs")]
    D4l[("D4 log chunks")]
    D4r[("D4 runners, tokens,<br/>secrets")]

    D6 -- "repo.pushed" --> P51
    P51 -- "processed mark" --> D6
    P51 -- "repository, ref, commit" --> P52
    P52 -- "file request" --> P3
    P3 -- ".git2-ci.yml at the commit" --> P52
    P52 -- "valid stages and jobs" --> P53
    P52 -- "invalid file error" --> P53
    P53 -- "pipeline and jobs<br/>(one per pushed ref)" --> D4p
    P53 -- "pipeline events" --> D6
    P4 -- "retry" --> P53

    RUN -- "job request with labels" --> P54
    D4p -- "queued jobs" --> P54
    D4r -- "runner token check, secrets" --> P54
    P54 -- "lease" --> D4p
    P54 -- "archive request" --> P3
    P3 -- "commit archive" --> P54
    P54 -- "job spec, secrets,<br/>commit files" --> RUN

    RUN -- "heartbeats, log chunks,<br/>job result, artifacts" --> P55
    P4 -- "cancel" --> P55
    P55 -- "log" --> D4l
    P55 -- "job status, next stage" --> D4p
    P55 -- "cancel request" --> RUN
    P55 -- "artifacts" --> OBJ
    P55 -- "job and pipeline events" --> D6

    P4 -- "pipeline queries" --> P57
    D4p -- "pipelines, jobs" --> P57
    D4l -- "log" --> P57
    OBJ -- "artifacts for download" --> P57
    P57 -- "pipelines, jobs,<br/>live log, artifacts" --> P4

    P6 -- "registration tokens, pause,<br/>remove, instance secrets" --> P56
    P4 -- "repository secrets" --> P56
    RUN -- "registration" --> P56
    P56 -- "runner token" --> RUN
    P56 <--> D4r
    P56 -- "runners and their health" --> P6
```

Process 5 of Level 1, broken down; its inputs and outputs match the parent's.

| Subprocess | Data in → data out |
|---|---|
| 5.1 Take push event | `repo.pushed` → ref and commit (FR-04). |
| 5.2 Read and check `.git2-ci.yml` | File from process 3 → jobs or error (FR-50). |
| 5.3 Create pipeline and jobs | One per pushed ref; retries too (FR-51, FR-60). |
| 5.4 Hand out jobs | Job, secrets and files → runner (FR-54). |
| 5.5 Collect logs and results | Logs, results, artifacts → D4, storage (FR-56). |
| 5.6 Manage runners and secrets | Registrations and secrets → D4 (FR-66). |
| 5.7 Serve pipelines and logs | Pipelines and logs → process 4 (FR-58). |
