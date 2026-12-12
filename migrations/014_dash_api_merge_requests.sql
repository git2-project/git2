-- dash-api: merge requests and their approvals in the dash_api schema (WBS-8.2, part 1)
-- Commits, branches and diffs stay in git-svc and are read live; these
-- tables keep only what git-svc has no notion of. Users are auth-svc's and
-- referenced by ID only, without foreign keys, as in 012. Every statement
-- is idempotent.

-- The last merge request number of each repository. A new merge request
-- takes mr_seq + 1 in the same transaction as its insert, so numbers are
-- dense per repository and never reused.
ALTER TABLE dash_api.repositories
    ADD COLUMN IF NOT EXISTS mr_seq INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS dash_api.merge_requests (
    id            UUID        PRIMARY KEY,
    repo_id       UUID        NOT NULL REFERENCES dash_api.repositories (repo_id) ON DELETE CASCADE,
    number        INTEGER     NOT NULL,
    title         TEXT        NOT NULL,
    description   TEXT        NOT NULL DEFAULT '',
    state         TEXT        NOT NULL DEFAULT 'open',
    author_id     UUID        NOT NULL,
    -- Branch names without refs/heads/.
    source_branch TEXT        NOT NULL,
    target_branch TEXT        NOT NULL,

    -- A merge dash-api asked git-svc for and has no answer to yet: the
    -- source commit, who asked and how. If git-svc merged but the answer
    -- or the save below was lost, the next read finds the source merged
    -- with this commit and finishes the merge request.
    merging_sha      TEXT,
    merging_by       UUID,
    merging_strategy TEXT,

    -- Set once merged. The merge request's diff is then git-svc's
    -- CompareRefs(diff_base_sha, source_sha), which still works after the
    -- source branch is deleted.
    merge_strategy   TEXT,
    merged_by        UUID,
    merged_at        TIMESTAMPTZ,
    diff_base_sha    TEXT,
    source_sha       TEXT,
    merge_commit_sha TEXT,

    closed_by  UUID,
    closed_at  TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT merge_requests_number_key     UNIQUE (repo_id, number),
    CONSTRAINT merge_requests_state_check    CHECK (state IN ('open', 'closed', 'merged')),
    CONSTRAINT merge_requests_title_check    CHECK (title <> ''),
    CONSTRAINT merge_requests_branches_check CHECK (source_branch <> '' AND target_branch <> '' AND source_branch <> target_branch),
    CONSTRAINT merge_requests_strategy_check CHECK (
        (merge_strategy IS NULL OR merge_strategy IN ('merge_commit', 'squash', 'fast_forward')) AND
        (merging_strategy IS NULL OR merging_strategy IN ('merge_commit', 'squash', 'fast_forward'))),
    CONSTRAINT merge_requests_merged_check   CHECK ((state = 'merged') = (merged_at IS NOT NULL AND source_sha IS NOT NULL))
);

-- One open merge request per source and target branch.
CREATE UNIQUE INDEX IF NOT EXISTS merge_requests_open_pair_uq
    ON dash_api.merge_requests (repo_id, source_branch, target_branch) WHERE state = 'open';
-- The list: one repository, one state, newest first.
CREATE INDEX IF NOT EXISTS merge_requests_list_idx
    ON dash_api.merge_requests (repo_id, state, number DESC);

-- An approval (FR-41): one per user and merge request, with the source
-- commit the user approved. Withdrawing deletes the row.
CREATE TABLE IF NOT EXISTS dash_api.merge_request_approvals (
    merge_request_id UUID        NOT NULL REFERENCES dash_api.merge_requests (id) ON DELETE CASCADE,
    user_id          UUID        NOT NULL,
    sha              TEXT        NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (merge_request_id, user_id)
);
