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
| **Document version** | 2.0 |

## Change Log

| Version | Date | Author(s) | Section(s) affected | Change type | Description of change |
|---|---|---|---|---|---|
| 0.1 | 2026-11-02 | O. Y. Akıncı | All | Added | First Requirements Specification (WBS-18.4). |
| 0.2 | 2026-11-04 | B. Bostanbaşı | 2.1, 3 | Added | Dash requirements. |
| 0.3 | 2026-11-08 | C. Akın, A. Akcan, B. Bostanbaşı | 2, 3 | Added, updated | Platform and Backup requirements; Git core fixes. |
| 1.1 | 2026-11-22 | B. Bostanbaşı | 1–3 | Updated | Review fixes; "The system shall … when …" wording. |
| 2.0 | 2026-11-29 | All members (editor: Z. B. Süner) | All | Added, updated | Sections 4 and 5 added. Requirements and use cases shortened; merged IDs are left as gaps, and design details moved to the Software Design Report. |

---

## 1. Introduction

**git2** is an open-source Git platform installed on an organization's own servers with one command. Go microservices sit behind one HTTPS gateway, with **Dash** for developers (repositories, merge requests, issues, CI/CD) and **Admin** for administrators (users, SSO, runners, settings, backups). An encrypted backup restores the whole instance on a new server; a Python CLI and an MCP server serve developers and AI agents.

This report (WBS-18.5) extends the Requirements Specification (WBS-18.4, v1.1) with the user interface model (Section 4) and flow diagrams (Section 5).

**Priorities (MoSCoW):** **Must**: Plan baseline. **Should**: completes a feature; cut only by change request (R-16). **Could**: optional (WBS-5.3, 6.2, 10.6). **Won't**: the Charter's out-of-scope items.

**Terms:** **MR**: merge request. **PAT**: personal access token. **Snapshot**: one encrypted full backup.

---

## 2. System Requirements

### 2.1 Functional Requirements

| Requirement ID | Related task ID(s) | Related deliverable ID(s) | Functional requirement (natural language) | Priority | Verification / acceptance condition |
|---|---|---|---|---|---|
| FR-01 | T-01 | D-01 | All functions shall be a REST API under `/api`, in one OpenAPI 3 spec. | Must | Contract tests pass. |
| FR-02 | T-01 | D-01 | The gateway shall be the only published port, with TLS, routing the API, Git and both UIs. | Must | No other port. |
| FR-03 | T-01, T-02 | D-01 | The gateway shall refuse requests without a valid token or PAT, except sign-in, setup and health. | Must | Bad tokens refused. |
| FR-04 | T-01 | D-01 | A ref-changing push shall write one `repo.pushed` event, delivered at least once. | Must | None when refused. |
| FR-05 | T-01 | D-01 | The gateway shall rate-limit each user or IP, and failed Git sign-ins. | Must | Over-limit refused. |
| FR-07 | T-01, T-11 | D-01, D-03 | Each service shall report its and its databases' health on an Admin page. | Must | A stopped service shows unhealthy. |
| FR-08 | T-02 | D-01, D-02, D-03 | One sign-in shall open Dash and Admin (administrators only), without revealing which emails exist. | Must | Non-admins refused. |
| FR-10, FR-11 | T-02 | D-01–D-03 | Refresh shall rotate the token pair (a replay ends the session); sign-out ends it at once, and expired or revoked tokens are refused. | Must | Replay and old tokens refused. |
| FR-14 | T-03 | D-01, D-03 | The system shall create, edit, disable and re-enable accounts when an admin requests it. | Must | Disabled user refused. |
| FR-15 | T-03 | D-01, D-03 | The system shall create and update organizations, teams and Read/Write/Maintain roles when an admin requests it. | Must | Admin E2E. |
| FR-16 | T-03 | D-01 | The server shall check permissions on every call; unreadable repositories look missing. | Must | Role matrix tests. |
| FR-17, FR-18 | T-03 | D-01, D-03 | The system shall issue a read-only or read-write PAT (shown once), and list or revoke PATs, when a user requests it. | Must | Read-only cannot write; revoked fails. |
| FR-19 | T-03 | D-01, D-03 | The system shall add, list and delete a user's SSH keys when the user requests it. | Must | Bad keys refused. |
| FR-20 | T-03 | D-01, D-03 | There shall be no self-registration; accounts come from admins, the wizard, or OIDC/LDAP. | Must | No sign-up. |
| FR-21, FR-22 | T-04 | D-01–D-03 | The system shall save OIDC settings when an admin submits them; OIDC sign-in creates or links an account by verified email. | Must | Wrong issuer refused; link works. |
| FR-23, FR-24 | T-04 | D-01, D-03 | The system shall save and test LDAP settings when an admin submits them; groups map to teams at each sign-in. | Must | Teams follow groups. |
| FR-25 | T-05 | D-01, D-02 | The system shall create a repository (default branch `main`) when a user requests it, with a valid name unique per owner. | Must | Bad names refused. |
| FR-26 | T-05 | D-01, D-02 | The system shall delete a repository when a Maintain user types its name, freeing the name. | Must | Name reusable. |
| FR-27 | T-05, T-03 | D-01 | The system shall serve `git` over HTTPS when the client signs in with username and PAT: fetch with Read, push with Write. | Must | Real `git` tests. |
| FR-29 | T-05 | D-01 | The system shall serve `git` over SSH when the client uses a registered key. | Could (optional, WBS-5.3) | Unknown key fails. |
| FR-30 | T-06 | D-02 | Files shall be browsable per branch or tag, with highlighting and line links; binary files download, large files show their start, LFS files their pointer. | Must | E2E with such files. |
| FR-97 | T-06 | D-02 | An owner's readable repositories shall list by name, paged. | Must | Unreadable not listed. |
| FR-98 | T-06 | D-02 | Empty repositories shall show the clone URL and first-push commands. | Should | Tree after a push. |
| FR-31 | T-06 | D-02 | History and commit diffs shall show per branch, directory or file. | Must | Matches `git log`. |
| FR-33 | T-06 | D-02 | Default-branch text search shall return matching lines. | Could (optional, WBS-6.2) | Matches `git grep`. |
| FR-34, FR-35 | T-07 | D-01, D-02 | The system shall save protected-branch rules when a Maintain user sets them, and refuse disallowed pushes, force-pushes and deletions. | Must | Branch unchanged. |
| FR-36 | T-07, T-08 | D-01, D-02 | Protected-branch merges shall need an allowed user and enough approvals. | Must | Refused until approved. |
| FR-37 | T-07 | D-01 | Git LFS shall work over HTTPS with Git permissions, without locking. | Must | Read-only cannot upload. |
| FR-38, FR-39 | T-08 | D-01, D-02 | The system shall open, close and reopen MRs (`!n`) when a Write user requests it; commits and diff follow source pushes. | Must | E2E. |
| FR-40 | T-08 | D-01, D-02 | The system shall save line, general and reply comments when a Read user posts them; changed lines mark them outdated. | Must | Survive a reload. |
| FR-41 | T-08 | D-01, D-02 | The system shall record an approval or its withdrawal when a Write user gives it. | Must | E2E (M2). |
| FR-42 | T-08 | D-01, D-02 | Merges shall use merge commit, squash or fast-forward. | Must | Matches `git log`. |
| FR-43 | T-08 | D-01, D-02 | Conflicts and impossible fast-forwards shall block a merge, with the reason shown. | Must | Target unchanged. |
| FR-45, FR-46 | T-09 | D-01, D-02 | The system shall create issues (`#n`) and comments when a Read user submits them, and set labels, milestones and assignees, with history, for Write users; authors and Write users close issues. | Must | E2E. |
| FR-47 | T-09 | D-01, D-02 | Issue filters shall persist in the URL. | Should | Copied URL works. |
| FR-48 | T-09 | D-01, D-02 | An `@username` mention shall notify that user once. | Must | Unknown names ignored. |
| FR-49 | T-09 | D-01, D-02 | Notifications and unread counters shall update live and can be marked read. | Must | No reload needed. |
| FR-50, FR-52 | T-10 | D-04, D-02 | Pipelines shall come from `.git2-ci.yml` with a published JSON schema; an invalid file fails the pipeline, showing why. | Must | Error visible. |
| FR-51 | T-10, T-01 | D-04 | The system shall create one pipeline per pushed ref with `.git2-ci.yml` when a push arrives. | Must | Repeats create none. |
| FR-53, FR-54 | T-10, T-11 | D-04 | Stages shall run in order, jobs in parallel, each once on a matching unpaused runner, surviving restarts; a failure skips later stages. | Must | Three-stage test (M3); no job lost. |
| FR-55 | T-10 | D-04 | Each job shall run in a fresh, unprivileged, limited container with the commit's files, removed afterwards. | Must | No container left. |
| FR-56, FR-57 | T-10 | D-04, D-02 | Job logs shall stream live and be stored; artifacts are downloadable by Read users. | Must | Log identical; checksums match. |
| FR-58, FR-59 | T-10, T-08 | D-02 | Dash shall show pipelines and stage graphs, and MRs the latest status, warning at merge if it failed. | Must | E2E (M3). |
| FR-60 | T-10 | D-04, D-02 | The system shall cancel or retry a pipeline, or retry one job, when a Write user requests it. | Must | Test per action. |
| FR-61 | T-10 | D-04 | Failed jobs shall show their reason (script, timeout, lost runner). | Should | Test per reason. |
| FR-62 | T-10 | D-04, D-02, D-03 | The system shall store an encrypted, write-only CI secret when a Maintain user or admin defines it, and give it to jobs. | Should | Not readable back. |
| FR-63 | T-10 | D-04 | Declared caches shall restore per branch. | Could (optional, WBS-10.6) | Second run hits. |
| FR-64 | T-11 | D-03 | A setup wizard shall create the first admin, then disappear. | Must | Then sign-in shows. |
| FR-65 | T-11 | D-03 | The system shall save instance, sign-in, runner and backup settings when an admin edits them. | Must | Change audited. |
| FR-66, FR-67 | T-11, T-10 | D-03, D-04 | The system shall issue one-time expiring runner tokens and list, pause, resume or remove runners when an admin requests it. | Must | Reuse refused; paused runner idle. |
| FR-68 | T-11 | D-03 | Every admin action shall be audited (actor, action, time, object), unchangeable and searchable. | Must | No edit path. |
| FR-70 | T-12 | D-05 | Snapshots shall hold all data, repositories, LFS objects, settings and secrets, consistently, in one encrypted archive with checksums. | Must | Consistent under pushes. |
| FR-72, FR-73 | T-12 | D-05, D-03 | Snapshots shall run nightly and on demand, to S3-compatible storage or local disk. | Must | Both tested. |
| FR-74 | T-12 | D-05, D-03 | Backup runs shall be logged with errors shown. | Should | Failure shown. |
| FR-100 | T-12 | D-05, D-03 | Retention shall keep the newest N snapshots; deletions are audited. | Should | Oldest deleted. |
| FR-75, FR-76 | T-12 | D-05, D-06 | `git2ctl restore`, given a snapshot and the private key, shall verify checksums and the key before writing, then restore everything on a fresh server. | Must | Weekly restore test (M4). |
| FR-77, FR-78 | T-13 | D-06 | `git2ctl install` shall deploy with Compose until healthy; `git2ctl upgrade` shall migrate and keep all data. | Must | Timed install; data intact. |
| FR-79 | T-13 | D-06 | A Helm chart shall deploy one Deployment per service. | Must | Installs on k3d. |
| FR-80 | T-13 | D-06 | Releases shall publish amd64 and arm64 images. | Must | Both listed. |
| FR-81 | T-13 | D-06 | An all-in-one image shall be published. | Should | Smoke test. |
| FR-82 | T-13, T-17 | D-06 | A public HTTPS reference instance shall run the latest release. | Must | Live on demo day. |
| FR-83, FR-84 | T-14 | D-07 | The CLI shall install with `pipx`, sign in with a PAT, and clone, stage, commit, branch, push and pull. | Must | CLI tests. |
| FR-85 | T-14 | D-07 | The CLI shall open, list, comment on and approve MRs. | Must | CLI tests. |
| FR-86 | T-14 | D-07 | The CLI shall offer a terminal UI. | Must | TUI tests. |
| FR-87, FR-88 | T-15 | D-08 | git2-mcp shall run beside the agent with the URL, a PAT and optional read-only mode, offering tools for repositories, files, issues, MRs, pipelines and, with FR-33, code search. | Must | Each tool works. |
| FR-89 | T-15 | D-08 | Read-only mode shall hide and refuse write tools. | Must | No API call made. |
| FR-90 | T-15 | D-08 | API refusals shall become tool errors. | Should | Revoked token errors. |
| FR-91, FR-94 | T-16 | D-09, D-01 | The gateway shall serve API docs at `/api/docs`; each repository has a current README and CLAUDE.md. | Must | Paths listed; checklist. |
| FR-92, FR-93 | T-16 | D-09 | Releases shall ship an install and admin guide and a Dash user guide. | Must | An outsider uses them. |
| FR-95, FR-96 | T-17 | D-01–D-04, D-06 | The full developer flow and, on a fresh install, the admin flow shall work end to end. | Must | E2E passes. |

**Functional requirement notes:**

- T-01–T-17 each have an FR; T-18 has no system behavior. Roles are in 3.1; repositories belong to a user or an organization, and MRs stay within one repository (no forks).
- FR-29, FR-33 and FR-63 are optional. Under R-16, FR-42 may drop to one strategy and FR-07 to a minimal health page.

### 2.2 Non-functional Requirements

| Requirement ID | Quality attribute | Non-functional requirement (natural language) | Applies to | Verification / measurement |
|---|---|---|---|---|
| NFR-01 | Security (access control) | Every endpoint outside FR-03 needs authentication and a server-side permission check. | All; FR-16 | Allow/deny tests. |
| NFR-02 | Security (credentials) | Passwords are stored only as salted slow hashes. | auth-svc | Unit tests. |
| NFR-03 | Security (tokens) | Access tokens are signed and expire; other tokens are stored hashed. | auth-svc, ci-svc | Tampering tests. |
| NFR-04 | Security (transport) | External traffic uses TLS; plain HTTP only on loopback. | Gateway | HTTP refused. |
| NFR-05 | Security (backups) | Snapshots are encrypted before leaving the server, never stored with the private key. | backup-svc | Keyless open fails. |
| NFR-06 | Security (CI secrets) | CI secrets are encrypted with a key kept outside the database. | ci-svc | Ciphertext only. |
| NFR-07 | Security (CI isolation) | Jobs run unprivileged and limited, one container each, on a separate host. | git2-runner | Inspection. |
| NFR-09 | Security (standard) | The system passes OWASP ASVS Level 1 V2, V3 and V4. | All | W9 checklist. |
| NFR-10 | Privacy / data sovereignty | Data stays on customer infrastructure; no telemetry. | All | Egress capture. |
| NFR-11 | Performance (API) | Page API p95 is below 300 ms on the demo VM. | APIs, gateway | W8 load test. |
| NFR-12 | Performance (Git) | A 100 MB HTTPS clone takes under 2× plain `git http-backend`. | git-svc | W8 benchmark. |
| NFR-13 | Performance (CI start) | A queued job starts on an idle runner within 5 s. | ci-svc, runner | Timestamps. |
| NFR-14 | Performance (live logs) | A log line reaches the browser within 2 s. | ci-svc, dash-web | Timestamps. |
| NFR-15 | Usability (installation) | `git2ctl install` finishes within 10 minutes on a clean host. | git2ctl | Timed install. |
| NFR-16 | Usability (learnability) | A new user opens a first merge request within 10 minutes unaided. | Dash | 3 outsiders. |
| NFR-17 | Usability (consistency) | Dash and Admin look alike and share one sign-in page. | Web apps | Review. |
| NFR-18 | Accessibility | Main pages are keyboard-usable, WCAG 2.1 AA, Lighthouse ≥ 90. | Web apps | Lighthouse. |
| NFR-19 | Reliability (restart) | Every service recovers from a crash unaided. | All | Kill test. |
| NFR-20 | Reliability (events) | Events arrive at least once; consumers ignore repeats. | Event services | Duplicate tests. |
| NFR-21 | Reliability (Redis) | Losing Redis loses no durable data, and jobs resume. | All | Redis kill test. |
| NFR-22 | Reliability (fault signalling) | Database or Redis faults are server errors, never sign-in failures. | All | Unit tests. |
| NFR-23 | Recoverability | Restore reproduces the snapshot, except sessions. | backup-svc | Weekly restore. |
| NFR-24 | Portability (architecture) | All images run on amd64 and arm64. | Images | arm64 smoke test. |
| NFR-25 | Portability (platform) | git2 runs on Compose and Kubernetes. | Deployment | Both installs. |
| NFR-26 | Portability (storage) | Backups and artifacts work with any S3-compatible bucket or local disk. | backup-svc, ci-svc | Both tested. |
| NFR-27 | Compatibility | Unmodified `git`, `git-lfs` and MCP agents work; runners are Linux only. | git-svc, git2-mcp | Client tests. |
| NFR-28 | Maintainability (contracts) | APIs are contract-first and approved by their owners. | All | Contract checks. |
| NFR-29 | Maintainability (tests) | Each Go service has at least 60% test coverage by W8. | Go services | CI coverage. |
| NFR-32 | Observability | Services export traces and metrics, with dashboards. | All | Integration instance. |
| NFR-33 | Openness / licensing | Source is public under an OSI-approved license. | All repositories | LICENSE at v1.0.0. |
| NFR-35 | Security (containers) | Every git2 container runs without root, read-only. | Images | Smoke test. |

**Non-functional requirement notes / assumptions:**

- **Demo VM:** 4 vCPU, 8 GB, 20 users, 50 repositories. NFR-11–NFR-18 and NFR-29 thresholds come from Plan §1.4.
- **NFR-09 exception:** in a Redis outage, a revoked token may work for 15 minutes.

---

## 3. Use Cases

### 3.1 User Types

| User type ID | User type / actor | Description and responsibilities | Goals / typical actions | Related requirement ID(s) |
|---|---|---|---|---|
| UT-01 | Software developer | Read or Write role. | Code, MRs, issues, pipelines. | FR-08–FR-11, FR-17–FR-19, FR-25–FR-60, FR-83–FR-86, FR-97, FR-98 |
| UT-02 | Team lead / code reviewer | Usually Maintain role. | Review, merge, protect, plan. | FR-26, FR-34–FR-36, FR-40–FR-47, FR-59–FR-62 |
| UT-03 | Instance administrator (IT) | Administrator flag; uses Admin. | Users, SSO, runners, backups, audit. | FR-14–FR-24, FR-62, FR-64–FR-74, FR-100 |
| UT-04 | Platform operator | Host shell; keeps the backup key. | Install, upgrade, restore. | FR-75–FR-82, FR-92 |
| UT-05 | AI coding agent (external) | MCP client acting as its PAT owner. | Code, issues, MRs, pipelines. | FR-16, FR-17, FR-87–FR-90 |
| UT-06 | Identity provider (external system) | OIDC or LDAP. | Authenticate; supply groups. | FR-21–FR-24 |
| UT-07 | CI runner (git2-runner) | Separate Docker host, runner token. | Run jobs, report results. | FR-54–FR-57, FR-61, FR-66, FR-67 |
| UT-08 | Object storage (external system) | Bucket or disk. | Store snapshots, artifacts. | FR-57, FR-70, FR-72, FR-75 |
| UT-09 | Backup schedule (time) | backup-svc timer. | Start backups. | FR-73 |

**Access or role distinctions:** Only administrators use Admin. Repository roles come directly or through a team; organization roles cover its repositories:

| Action | Read | Write | Maintain |
|---|:-:|:-:|:-:|
| Browse, clone, fetch, download artifacts, view pipelines | ✓ | ✓ | ✓ |
| Create issues; comment | ✓ | ✓ | ✓ |
| Push unprotected branches; open and approve MRs; set labels, milestones, assignees; cancel or retry pipelines | | ✓ | ✓ |
| Merge into unprotected branches | | ✓ | ✓ |
| Protect branches; CI secrets; delete the repository; create organization repositories | | | ✓ |
| Push or merge into a protected branch | as the branch rules allow (FR-34–FR-36) | | |

UT-04 needs no role; UT-05 is limited by token scopes (FR-89); UT-07 cannot call the user API.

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

`git2ctl install` runs in eight minutes; the wizard creates the first administrator.

**SC-02: Connecting the directory**  
**Persona:** P-03: Murat  

Murat connects LDAP and OIDC, maps groups to teams and registers a runner.

**SC-03: First push**  
**Persona:** P-01: Deniz  

Deniz signs in, pushes to a new repository with a PAT and browses it.

**SC-04: A pipeline on every push**  
**Persona:** P-01: Deniz  

A push starts a pipeline; a failed test skips later stages, and after the fix Deniz gets the artifact.

**SC-05: Reviewing and merging**  
**Persona:** P-02: Selin  

Selin comments, approves and, once green, squash-merges into protected `main`.

**SC-06: Protecting `main`**  
**Persona:** P-02: Selin  

Selin protects `main` against direct pushes; large files use Git LFS.

**SC-07: Planning a release**  
**Persona:** P-02: Selin  

Selin plans a release with issues and mentions `@deniz`, who is notified.

**SC-08: Working from the terminal**  
**Persona:** P-04: Kerem  

Kerem commits, pushes and reviews merge requests in the `git2` terminal UI.

**SC-09: An AI agent helps**  
**Persona:** P-01: Deniz  

Read-only, the agent's writes are refused; with write access it opens an MR as Deniz.

**SC-10: Backups and restore**  
**Persona:** P-03: Murat  

Nightly backups keep 30 snapshots; after a disk loss, `git2ctl restore` recovers all.

**SC-11: Investigating and upgrading**  
**Persona:** P-03: Murat  

The audit log explains a paused runner; later, `git2ctl upgrade` keeps all data.

**SC-12: Installing on Kubernetes**  
**Persona:** P-05: Aylin  

Aylin installs the Helm chart on arm64 and scales only `dash-api`.

**SC-13: Automating with the API**  
**Persona:** P-04: Kerem  

Kerem scripts repositories from `/api/docs`; bursts are rate-limited and Read-only callers refused.

#### User Stories Linked to the Project Plan

| Scenario ID | Project Plan WBS activity ID | User story | Related requirement ID(s) |
|---|---|---|---|
| SC-13 | WBS-1.1 | **US-01**: As a client developer, I want an OpenAPI 3 contract to generate clients. | FR-01 |
| SC-01 | WBS-1.2 | **US-02**: As a user, I want one HTTPS address so that traffic is encrypted. | FR-02, FR-03 |
| SC-04 | WBS-1.3 | **US-03**: As a developer, I want a pipeline per pushed ref so that none is skipped. | FR-04, FR-51 |
| SC-13 | WBS-1.4 | **US-04**: As an administrator, I want rate limits so that scripts cannot slow git2. | FR-05 |
| SC-03 | WBS-2.1 | **US-05**: As a developer, I want safe sessions so that stolen tokens fail. | FR-08, FR-10, FR-11 |
| SC-01 | WBS-2.2 | **US-06**: As an administrator, I want one sign-in page for both planes. | FR-08, FR-11 |
| SC-02 | WBS-3.1 | **US-07**: As an administrator, I want teams and roles so that access is exact. | FR-14–FR-16, FR-20 |
| SC-09 | WBS-3.2 | **US-08**: As a developer, I want revocable scoped tokens and SSH keys. | FR-17–FR-19 |
| SC-02 | WBS-4.1 | **US-09**: As an administrator, I want OIDC so that no extra password exists. | FR-21, FR-22 |
| SC-02 | WBS-4.2 | **US-10**: As an administrator, I want access to follow LDAP groups. | FR-23, FR-24 |
| SC-03 | WBS-5.1 | **US-11**: As a developer, I want self-service repositories so that I skip IT. | FR-25, FR-26 |
| SC-03 | WBS-5.2 | **US-12**: As a developer, I want Git over HTTPS so that I keep my tools. | FR-27 |
| SC-03 | WBS-5.3 | **US-13** *(optional)*: As a developer, I want Git over SSH so that I need no token. | FR-29 |
| SC-03 | WBS-6.1 | **US-14**: As a developer, I want code browsing so that I need not clone. | FR-30, FR-31, FR-97, FR-98 |
| SC-09 | WBS-6.2 | **US-15** *(optional)*: As a developer, I want code search so that I find definitions. | FR-33 |
| SC-06 | WBS-7.1 | **US-16**: As a team lead, I want protected `main` and LFS for clean history. | FR-34–FR-37 |
| SC-05 | WBS-8.1 | **US-17**: As a reviewer, I want merge strategies and conflict checks. | FR-39, FR-42, FR-43 |
| SC-05 | WBS-8.2 | **US-18**: As a developer, I want reviewable merge requests. | FR-38, FR-40, FR-41 |
| SC-07 | WBS-9.1 | **US-19**: As a team lead, I want issues and milestones beside the code. | FR-45–FR-49 |
| SC-04 | WBS-10.1 | **US-20**: As a developer, I want a CI JSON schema for my editor. | FR-50, FR-52 |
| SC-04 | WBS-10.2 | **US-21**: As an administrator, I want isolated, unprivileged job containers. | FR-55 |
| SC-04 | WBS-10.3 | **US-22**: As a developer, I want pipelines on push so that every commit is tested. | FR-51, FR-53, FR-54, FR-61, FR-62 |
| SC-04 | WBS-10.4 | **US-23**: As a developer, I want live logs and artifacts so that I see failures early. | FR-56, FR-57 |
| SC-05 | WBS-10.5 | **US-24**: As a reviewer, I want pipeline status on merge requests. | FR-58–FR-60 |
| SC-04 | WBS-10.6 | **US-25** *(optional)*: As a developer, I want caches so that pipelines run faster. | FR-63 |
| SC-01 | WBS-11.1 | **US-26**: As an administrator, I want a setup wizard so that I edit no files. | FR-64–FR-67 |
| SC-11 | WBS-11.2 | **US-27**: As an administrator, I want audit and health views. | FR-07, FR-68 |
| SC-10 | WBS-12.1 | **US-28**: As an administrator, I want one encrypted snapshot that rebuilds git2. | FR-70 |
| SC-10 | WBS-12.2 | **US-29**: As an administrator, I want scheduled backups so that none are forgotten. | FR-72–FR-74 |
| SC-10 | WBS-12.3 | **US-30**: As an operator, I want one-command restore so that no code is lost. | FR-75, FR-76 |
| SC-01 | WBS-13.1 | **US-31**: As an operator, I want Docker Compose so that one host suffices. | FR-77 |
| SC-01, SC-11 | WBS-13.2 | **US-32**: As an operator, I want one-command install and upgrade. | FR-77, FR-78 |
| SC-12 | WBS-13.3 | **US-33**: As a platform engineer, I want a Helm chart to scale services. | FR-79 |
| SC-12 | WBS-13.4 | **US-34**: As an operator, I want multi-arch images and a live instance to try git2. | FR-80–FR-82 |
| SC-08 | WBS-14.1 | **US-35**: As a terminal user, I want a Git CLI so that one tool suffices. | FR-83, FR-84 |
| SC-08 | WBS-14.2 | **US-36**: As a terminal user, I want a TUI to review without a browser. | FR-85, FR-86 |
| SC-09 | WBS-15.1 | **US-37**: As a developer, I want a read-only MCP mode so that my agent stays limited. | FR-87–FR-90 |
| SC-01 | WBS-16.1 | **US-38**: As an operator, I want an admin guide so that I work unaided. | FR-92 |
| SC-03 | WBS-16.2 | **US-39**: As a developer, I want a user guide so that I learn alone. | FR-93 |
| SC-13 | WBS-16.3 | **US-40**: As a script author, I want `/api/docs` matching my version. | FR-91 |
| - | WBS-16.4 | **US-41**: As a contributor, I want README and CLAUDE.md files. | FR-94 |
| SC-05, SC-02 | WBS-17.2 | **US-42**: As an evaluator, I want git2 to work as one product. | FR-95, FR-96 |

WBS-17.1, 17.3 and 18.1–18.8 are internal (integration, release, management) and need no story.

### 3.3 Use Case Diagrams

UML use case style: actors are rectangles, use cases rounded boxes, the outer box the system; solid arrows from initiating actors, plain lines to supporting ones, dashed arrows «include» or «extend».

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

**Notes:** UT-01 and UT-02 use Dash, the CLI or Git; UT-03 Admin; UT-04 the host; UT-05 git2-mcp; UT-06–UT-09 support. Relationships are in 3.3.2–3.3.12.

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

**Diagram notes:** SSO or LDAP sign-in extends UC-04 once a provider is connected (UC-03).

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

**Diagram notes:** The CLI and git2-mcp also use UC-09.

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

**Diagram notes:** Every push checks branch rules and records one `repo.pushed`; LFS and SSH extend UC-10, search UC-12.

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

**Diagram notes:** A merge triggers UC-21.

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

**Diagram notes:** Runners are registered in UC-03; secrets and cache extend UC-21 when defined.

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

**Diagram notes:** The wizard runs once; UC-07 is in 3.3.2.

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

**Diagram notes:** Tool calls use the owner's scoped PAT.

### 3.4 Use Cases

#### 3.4.1 Use Case Coverage Matrix

| Project Plan task ID | Use case ID(s) |
|---|---|
| T-01 | UC-09, UC-10, UC-21 |
| T-02 | UC-04 |
| T-03 | UC-04, UC-07 |
| T-04 | UC-03, UC-04 |
| T-05 | UC-10 |
| T-06 | UC-12 |
| T-07 | UC-10, UC-14, UC-18 |
| T-08 | UC-16, UC-18 |
| T-09 | UC-19 |
| T-10 | UC-21, UC-03 |
| T-11 | UC-03 |
| T-12 | UC-25 |
| T-13 | UC-01 |
| T-14 | UC-27 |
| T-15 | UC-28 |
| T-16 | UC-09, UC-01 |
| T-17 | UC-10, UC-16, UC-18, UC-21 (FR-95); UC-01, UC-03, UC-07 (FR-96) |
| T-18 | (none) |

The optional FR-29, FR-33 and FR-63 extend UC-10, UC-12 and UC-21. Each use case is one user goal; T-17 runs them end to end.

#### 3.4.2 UC-01: Install and Upgrade git2

| Field | Description |
|---|---|
| **Goal / Purpose** | git2 running on the organization's own server. |
| **Actor(s)** | UT-04 |
| **Related Project Plan task(s)** | T-13, T-16 |
| **Related functional requirement(s)** | FR-77–FR-82, FR-92 |

**Pre-condition(s):** A Docker host, DNS name and certificate.

**Main success flow:**

1. **Operator:** Runs `git2ctl install`, following the guide.
2. **System:** Starts every service and prints the HTTPS address once all are healthy.
3. **Operator:** Opens the address; the setup wizard follows (UC-03).

**Alternative flows:**

- **A1: Upgrade (from step 1):** `git2ctl upgrade` keeps all data.

**Exception / error flows (if applicable):**

- **E1: Prerequisite missing (step 2):** Named; nothing installed.

**Post-condition(s):** git2 healthy within 10 minutes.

#### 3.4.3 UC-03: Set Up and Administer the Instance

| Field | Description |
|---|---|
| **Goal / Purpose** | Configure git2 without editing server files. |
| **Actor(s)** | UT-03; UT-06, UT-07 (supporting) |
| **Related Project Plan task(s)** | T-11, T-04, T-10 |
| **Related functional requirement(s)** | FR-07, FR-20, FR-21, FR-23, FR-24, FR-64–FR-68 |

**Pre-condition(s):** git2 installed (UC-01).

**Main success flow:**

1. **Administrator:** Creates the first administrator account in the setup wizard.
2. **Administrator:** Connects OIDC and LDAP; maps groups to teams.
3. **Administrator:** Registers a runner.
4. **System:** Tests, saves and audits each.

**Alternative flows:**

- **A1: Later visits (from step 2):** Settings, runners, audit log and health.

**Exception / error flows (if applicable):**

- **E1: Bad settings or used token (step 4):** Nothing saved.

**Post-condition(s):** Every change audited.

#### 3.4.4 UC-04: Sign In and Manage Access

| Field | Description |
|---|---|
| **Goal / Purpose** | One sign-in for both planes; revocable tokens for tools. |
| **Actor(s)** | UT-01–UT-03; UT-06 (supporting) |
| **Related Project Plan task(s)** | T-02, T-03, T-04 |
| **Related functional requirement(s)** | FR-08–FR-14, FR-17–FR-19, FR-22, FR-23 |

**Pre-condition(s):** An active or provider account.

**Main success flow:**

1. **User:** Signs in by password, SSO or LDAP.
2. **System:** Opens the app; the other plane needs no new sign-in.
3. **User:** Creates a scoped token (shown once) or adds an SSH key.
4. **User:** Signs out; the session ends everywhere.

**Alternative flows:**

- **A1: Revoke (from step 3):** The token or key stops working at once.

**Exception / error flows (if applicable):**

- **E1: Wrong credentials or disabled account (step 1):** Refused with the reason.

**Post-condition(s):** One session for both planes.

#### 3.4.5 UC-07: Manage Users, Organizations and Teams

| Field | Description |
|---|---|
| **Goal / Purpose** | Each person reaches exactly the repositories they need. |
| **Actor(s)** | UT-03 |
| **Related Project Plan task(s)** | T-03 |
| **Related functional requirement(s)** | FR-14, FR-15, FR-16, FR-20, FR-68 |

**Pre-condition(s):** Administrator signed in.

**Main success flow:**

1. **Administrator:** Creates a user, organization and team.
2. **Administrator:** Grants the team Read, Write or Maintain.
3. **System:** Audits and applies each change.

**Alternative flows:**

- **A1: Disable a user (from step 1):** Access stops at once.

**Exception / error flows (if applicable):**

- **E1: Email or username taken (step 1):** Refused; nothing created.

**Post-condition(s):** Permissions apply at once.

#### 3.4.6 UC-09: Use the REST API and Its Reference

| Field | Description |
|---|---|
| **Goal / Purpose** | Programs use git2 through a documented API. |
| **Actor(s)** | UT-01, UT-05 |
| **Related Project Plan task(s)** | T-01, T-16 |
| **Related functional requirement(s)** | FR-01–FR-07, FR-16, FR-91–FR-94 |

**Pre-condition(s):** A token (UC-04).

**Main success flow:**

1. **Developer:** Looks up an endpoint in the API reference.
2. **Client:** Sends an HTTPS request with the token.
3. **System:** Checks token, rate limit and role, then answers.

**Alternative flows:**

- **A1: Guides (from step 1):** Install, admin and user guides; READMEs.

**Exception / error flows (if applicable):**

- **E1: Bad token, over limit or not permitted (step 3):** Documented error.

**Post-condition(s):** Every request answered or refused as documented.

#### 3.4.7 UC-10: Create a Repository and Use It with Git

| Field | Description |
|---|---|
| **Goal / Purpose** | Self-service repositories used with standard `git`. |
| **Actor(s)** | UT-01, UT-02 |
| **Related Project Plan task(s)** | T-05, T-07, T-01 |
| **Related functional requirement(s)** | FR-04, FR-25–FR-29, FR-35, FR-37 |

**Pre-condition(s):** Signed in, with a token (UC-04).

**Main success flow:**

1. **Developer:** Creates a repository with a valid, unused name.
2. **Developer:** Clones and pushes over HTTPS with `git`, large files through Git LFS.
3. **System:** Checks role and branch rules, updates branches, records the push for CI.

**Alternative flows:**

- **A1: Delete (from step 1):** A maintainer types the name; the name is free at once.

**Exception / error flows (if applicable):**

- **E1: Bad name, missing role or protected branch (step 1 or 3):** Refused.

**Post-condition(s):** Each accepted push recorded once.

#### 3.4.8 UC-12: Browse and Search Code

| Field | Description |
|---|---|
| **Goal / Purpose** | Read files and history without cloning. |
| **Actor(s)** | UT-01, UT-02 |
| **Related Project Plan task(s)** | T-06 |
| **Related functional requirement(s)** | FR-30–FR-33, FR-97, FR-98 |

**Pre-condition(s):** Read role.

**Main success flow:**

1. **Developer:** Picks a repository from the list.
2. **Developer:** Opens a file on a branch or tag.
3. **Developer:** Opens the history and a commit's diff.

**Alternative flows:**

- **A1: Search, optional (from step 2):** Matching lines on the default branch.

**Exception / error flows (if applicable):**

- **E1: No Read role (step 1):** Shown as not found.

**Post-condition(s):** Nothing changes.

#### 3.4.9 UC-14: Protect a Branch

| Field | Description |
|---|---|
| **Goal / Purpose** | `main` changes only through allowed, reviewed merges. |
| **Actor(s)** | UT-02 |
| **Related Project Plan task(s)** | T-07 |
| **Related functional requirement(s)** | FR-34, FR-35, FR-36 |

**Pre-condition(s):** Maintain role.

**Main success flow:**

1. **Team lead:** Sets push, merge and approval rules for a branch.
2. **System:** Applies them to every push (UC-10) and merge (UC-18).

**Alternative flows:**

- **A1: Change or remove (from step 1).**

**Exception / error flows (if applicable):**

- **E1: Not a maintainer, or no such branch (step 2):** Nothing saved.

**Post-condition(s):** Rules hold for every push and merge.

#### 3.4.10 UC-16: Open and Review a Merge Request

| Field | Description |
|---|---|
| **Goal / Purpose** | A change reviewed line by line before it is merged. |
| **Actor(s)** | UT-01, UT-02 |
| **Related Project Plan task(s)** | T-08 |
| **Related functional requirement(s)** | FR-38–FR-41, FR-48, FR-59 |

**Pre-condition(s):** Pushed branch; Write role.

**Main success flow:**

1. **Developer:** Opens merge request `!n` from a source to a target branch.
2. **Reviewer:** Comments on diff lines; mentioned users are notified.
3. **Developer:** Pushes a fix; diff and status update.
4. **Reviewer:** Approves.

**Alternative flows:**

- **A1: Close or reopen (from step 1).**

**Exception / error flows (if applicable):**

- **E1: Read role only (step 4):** May comment, not approve.

**Post-condition(s):** Comments and approvals visible to Read users.

#### 3.4.11 UC-18: Merge a Merge Request

| Field | Description |
|---|---|
| **Goal / Purpose** | Merge a reviewed change with the agreed strategy. |
| **Actor(s)** | UT-02 (UT-01 where rules allow) |
| **Related Project Plan task(s)** | T-08, T-07 |
| **Related functional requirement(s)** | FR-36, FR-42, FR-43, FR-59 |

**Pre-condition(s):** Merge request open (UC-16).

**Main success flow:**

1. **System:** Shows mergeability, approvals and pipeline status.
2. **Team lead:** Picks merge commit, squash or fast-forward.
3. **System:** Checks branch rules, merges and starts the target's pipeline (UC-21).

**Alternative flows:**

- **A1: Fast-forward impossible (from step 2):** Another strategy.

**Exception / error flows (if applicable):**

- **E1: Conflicts, unmet rules, or source changed since review (step 3):** Not merged; reason shown.

**Post-condition(s):** Target updated; merge request merged.

#### 3.4.12 UC-19: Track Work with Issues and Notifications

| Field | Description |
|---|---|
| **Goal / Purpose** | Plan work beside the code; hear mentions at once. |
| **Actor(s)** | UT-02, UT-01 |
| **Related Project Plan task(s)** | T-09 |
| **Related functional requirement(s)** | FR-45–FR-49 |

**Pre-condition(s):** Read role; Write for labels, milestones and assignees.

**Main success flow:**

1. **Team lead:** Creates an issue with labels, milestone and assignee.
2. **Team lead:** Comments mentioning `@deniz`.
3. **System:** Notifies Deniz live.
4. **Developer:** Opens the notification and closes the issue.

**Alternative flows:**

- **A1: Reopen (from step 4).**

**Exception / error flows (if applicable):**

- **E1: No Write role (step 1):** Created without labels or assignee.

**Post-condition(s):** History kept; notifications read.

#### 3.4.13 UC-21: Run and Follow a Pipeline

| Field | Description |
|---|---|
| **Goal / Purpose** | Every push built and tested in clean containers. |
| **Actor(s)** | UT-01; UT-07, UT-08 (supporting) |
| **Related Project Plan task(s)** | T-10, T-01 |
| **Related functional requirement(s)** | FR-04, FR-50–FR-63 |

**Pre-condition(s):** `.git2-ci.yml` and a runner (UC-03).

**Main success flow:**

1. **Developer:** Pushes (UC-10).
2. **System:** Creates one pipeline per pushed branch or tag.
3. **Runner:** Runs each stage's jobs in fresh containers.
4. **Developer:** Follows the live log and downloads artifacts.

**Alternative flows:**

- **A1: Cancel or retry (from step 4):** The pipeline or one job, by a Write user.

**Exception / error flows (if applicable):**

- **E1: Invalid file or failed job (step 2 or 3):** Shown with its reason; later stages skipped.

**Post-condition(s):** Results shown in Dash and the merge request.

#### 3.4.14 UC-25: Back Up and Restore git2

| Field | Description |
|---|---|
| **Goal / Purpose** | Everything backed up to owned storage and restorable with one command. |
| **Actor(s)** | UT-03, UT-09, UT-04; UT-08 (supporting) |
| **Related Project Plan task(s)** | T-12 |
| **Related functional requirement(s)** | FR-65, FR-68, FR-70–FR-76, FR-100 |

**Pre-condition(s):** Destination and public key set; private key kept off the instance.

**Main success flow:**

1. **Administrator:** Sets the schedule and retention in **Backups**.
2. **Backup schedule:** Starts a run; the system writes one encrypted snapshot.
3. **Operator:** After a loss, runs `git2ctl restore` with the private key on a fresh server.
4. **System:** Verifies checksums, then restores everything.

**Alternative flows:**

- **A1: Back up now (from step 2):** Started by the administrator; audited.

**Exception / error flows (if applicable):**

- **E1: Failed run, wrong key or damaged file (step 2 or 4):** Named; nothing else changes.

**Post-condition(s):** Snapshots readable only with the key; restores match them.

#### 3.4.15 UC-27: Work from the Terminal with the git2 CLI

| Field | Description |
|---|---|
| **Goal / Purpose** | Git work and merge requests from the terminal. |
| **Actor(s)** | UT-01 |
| **Related Project Plan task(s)** | T-14 |
| **Related functional requirement(s)** | FR-83–FR-86 |

**Pre-condition(s):** Python and pipx; a token (UC-04).

**Main success flow:**

1. **Developer:** Installs with pipx and signs in with the URL and token.
2. **Developer:** Clones, commits, branches, pushes and pulls in the terminal UI.
3. **Developer:** Opens a merge request with one command.

**Alternative flows:**

- **A1: Review (from step 3)** as in UC-16.

**Exception / error flows (if applicable):**

- **E1: Invalid token or refused push (any step):** The reason is shown.

**Post-condition(s):** Same as the browser.

#### 3.4.16 UC-28: Use git2 from an AI Agent Through MCP

| Field | Description |
|---|---|
| **Goal / Purpose** | An AI agent uses git2 with only its token's access. |
| **Actor(s)** | UT-05, UT-01 |
| **Related Project Plan task(s)** | T-15 |
| **Related functional requirement(s)** | FR-87–FR-90 |

**Pre-condition(s):** A scoped token (UC-04); an MCP client.

**Main success flow:**

1. **Developer:** Configures git2-mcp with the URL, token and optional read-only mode.
2. **Agent:** Calls a tool, for example `read_file`.
3. **System:** Acts as the token's owner (UC-09) and returns the result.

**Alternative flows:**

- **A1: Read-only (from step 2):** Writes refused.

**Exception / error flows (if applicable):**

- **E1: Refused (step 3):** Tool error.

**Post-condition(s):** Changes are the owner's.

---

## 4. User Interface Model

Seven wireframes show the main workflows of both planes in the shared UI kit; numbered markers match the list under each screen.

Other lists (teams, runners, audit log, health, providers, tokens, repositories, issues) reuse UI-03, forms reuse UI-01, and commit and issue pages reuse UI-04 and UI-05.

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

**Who and flow.** An administrator, once, after install (SC-01); leaves signed in to Admin.

1. **Steps.** Account, instance, confirmation.
2. **Setup token.** Printed by `git2ctl`; proves server control.
3. **Administrator account.** Email, username, password.
4. **Error.** A wrong token creates nothing.
5. **Continue.** Creates the account.

### 4.2 UI-02: Sign-In

![UI-02 Sign-in](images/ui-02-sign-in.svg)

**Who and flow.** Any signed-out user; leads to Dash, or Admin for administrators (FR-08).

1. **Error banner.** Why sign-in failed.
2. **Account type.** git2 or directory (FR-23).
3. **Credentials.** Username or email, password.
4. **SSO** button per provider (FR-22).
5. **No sign-up link** (FR-20).

### 4.3 UI-03: Admin: Users and Teams

![UI-03 Admin users and teams](images/ui-03-admin-users.svg)

**Who and flow.** Administrators, from the Admin menu (SC-02).

1. **Admin navigation.** All Admin screens.
2. **Search and filters.** Name, role, status.
3. **New user.** Opens the form (FR-14).
4. **Row actions.** Edit, disable, enable.
5. **Edit panel.** Role and teams; errors shown inline (FR-15).

### 4.4 UI-04: Dash: Repository and Code Browser

![UI-04 Repository and code browser](images/ui-06-code-browser.svg)

**Who and flow.** Developers, from the repository list (SC-03); tabs lead on.

1. **Repository tabs.** Code, commits, MRs, issues, pipelines, settings.
2. **Branch and tag picker.** Switches the view (FR-30).
3. **Breadcrumb.** Path back up.
4. **Clone URL.** First-push steps when empty (FR-98).
5. **File tree.** Opens folders and files.
6. **File view.** Highlighted lines and history (FR-31).

### 4.5 UI-05: Dash: Merge Request Review

![UI-05 Merge request review](images/ui-07-merge-request.svg)

**Who and flow.** Reviewers, from the MR list (SC-05); merging returns to it.

1. **Header.** `!n`, state, branches (FR-38).
2. **Diff.** Changed lines per file (FR-39).
3. **Comments.** Line comments and replies (FR-40).
4. **Pipeline status.** Links to UI-06 (FR-59).
5. **Approvals** given and needed (FR-41).
6. **Merge.** Strategy and blocking reasons (FR-42, FR-43).

### 4.6 UI-06: Dash: Pipeline and Live Log

![UI-06 Pipeline and live log](images/ui-09-pipeline.svg)

**Who and flow.** Developers, from Pipelines or UI-05 (SC-04).

1. **Pipeline actions.** Cancel or retry; Write role (FR-60).
2. **Stage graph.** Stages in order, jobs in parallel (FR-53, FR-58).
3. **Live log.** Lines within 2 s (FR-56, NFR-14).
4. **Artifacts.** Download kept files; failed jobs show why (FR-57, FR-61).

### 4.7 UI-07: Admin: Backups

![UI-07 Admin backups](images/ui-10-admin-backups.svg)

**Who and flow.** Administrators, from the Admin menu (SC-10).

1. **Back up now.** Starts a snapshot (FR-73).
2. **Destination and key.** Set by the operator (FR-72).
3. **Schedule and retention** (FR-100).
4. **Backup runs.** Status; failures show the error (FR-74).
5. **Restore hint.** `git2ctl restore` (FR-75).

---

## 5. Flow Diagrams

### 5.1 General Data Model

One PostgreSQL database holds **one schema per service**; only the owner uses it, so cross-schema links are logical foreign keys. Repositories are on git-svc's disk; LFS objects, artifacts and snapshots are in the bucket.

Crow's-foot notation (`||` one, `o|` zero or one, `}o` zero or more) gives cardinality and optionality. Columns marked PK, FK and UK are primary, foreign and unique keys; only key columns are shown. An entity is **built**, **in review**, **in progress** or **planned** (WBS named).

#### 5.1.1 Identity and Access (`auth_svc`)

```mermaid
erDiagram
    USERS ||--o{ TEAM_MEMBERS : "belongs to"
    ORGANIZATIONS ||--o{ TEAMS : has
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
| `USERS` | built | Accounts; disabled, never deleted (FR-14). |
| `ROLES` | built | Instance and team roles. |
| `TEAMS`, `TEAM_MEMBERS` | built | Teams and their members (FR-15). |
| `ORGANIZATIONS` | planned (WBS-3.1) | Own repositories; roles cover all of them (FR-15). |
| `SETUP_TOKEN` | built | The wizard's one-time token (FR-64). |
| `OIDC_PROVIDERS`, `USER_IDENTITIES` | in review | Providers and linked accounts (FR-21, FR-22). |
| `PERSONAL_ACCESS_TOKENS` | in progress (WBS-3.2) | Tokens and their scopes (FR-17). |
| `SSH_KEYS` | planned (WBS-3.2) | Public keys, one account each (FR-19). |
| `LDAP_GROUP_MAPPINGS` | planned (WBS-4.2) | The team an LDAP group fills (FR-24). |
| `AUDIT_LOG` | planned (WBS-11.2) | Who did what, never changed (FR-68). |

**Cardinalities.** A user has zero or more of each related entity; an organization has zero or more teams.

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
        uuid owner_id FK "auth_svc user or organization"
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
| `REPOSITORIES` | built | git-svc's record; names unique per owner (FR-25, FR-26). |
| `DASH_REPOSITORIES`, `REPOSITORY_GRANTS` | planned (WBS-6.1) | Visibility and granted roles (FR-16). |
| `PROTECTED_BRANCHES` | planned (WBS-7.1) | Rules per branch (FR-34–FR-36). |
| `MERGE_REQUESTS`, `MR_APPROVALS` | planned (WBS-8.1, 8.2) | Merge requests (`!n`) and approvals (FR-38, FR-41). |
| `COMMENTS` | planned (WBS-8.2, 9.1) | Comments, optionally on a diff line (FR-40). |
| `ISSUES`, `ISSUE_EVENTS`, `ISSUE_ASSIGNEES` | planned (WBS-9.1) | Issues (`#n`), history and assignees (FR-45, FR-46). |
| `LABELS`, `MILESTONES` | planned (WBS-9.1) | Per repository; an issue has at most one milestone. |
| `NOTIFICATIONS` | planned (WBS-9.1) | One per user and event, until read (FR-48, FR-49). |

**Cardinalities.** A repository has zero or more of each entity; a comment belongs to one MR or issue. All but `REPOSITORIES` are in `dash_api`.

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
| `OUTBOX`, `INBOX` | built | Event outboxes; the inbox drops repeats (FR-04). Unlinked: events concern any entity. |
| `SNAPSHOTS` | built (WBS-12.1) | Not a table: `snapshot.json` beside each encrypted archive in the bucket (FR-70). |
| `BACKUP_RUNS` | planned (WBS-12.2) | Runs and results (FR-74). |

**Cardinalities.** A pipeline has zero or more jobs; a job has zero or more log chunks and artifacts and at most one runner.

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

**Effect on the components.** Clients speak only JSON; gRPC stays inside. Events may repeat or reorder, so consumers are idempotent.

### 5.3 Data Flow Diagrams

Gane–Sarson notation: entities (user types of 3.1) are rectangles, processes numbered circles, stores (D1–D6, as in 5.1) cylinders, flows labelled arrows.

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

git2 is process 0. Developers push and review and get clones and views; administrators send settings; operators install and restore; agents call the API; identity providers sign users in; runners take jobs and return logs; storage keeps snapshots and artifacts; the schedule starts backups.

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

**Stores and balancing.** D1–D4 are the 5.1 schemas (D2 with repository disks), D5 Redis, D6 the outboxes. Every Level 0 flow appears on its process.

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
