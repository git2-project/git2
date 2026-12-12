package dashapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Merge requests in dash_api (migration 014). Commits, branches and diffs
// are git-svc's; a merge request keeps only its branches, its text, its
// state and, once merged, the commits that fix its diff.

const (
	mrOpen   = "open"
	mrClosed = "closed"
	mrMerged = "merged"
)

// MergeRequest is one row of dash_api.merge_requests. Zero UUIDs and empty
// strings stand for NULL.
type MergeRequest struct {
	ID           uuid.UUID
	RepoID       uuid.UUID
	Number       int
	Title        string
	Description  string
	State        string
	AuthorID     uuid.UUID
	SourceBranch string
	TargetBranch string

	// A merge asked of git-svc without an answer yet.
	MergingSHA      string
	MergingBy       uuid.UUID
	MergingStrategy string

	MergeStrategy  string
	MergedBy       uuid.UUID
	MergedAt       *time.Time
	DiffBaseSHA    string
	SourceSHA      string
	MergeCommitSHA string

	ClosedBy  uuid.UUID
	ClosedAt  *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Approval is one user's approval of a merge request, at a source commit.
type Approval struct {
	UserID    uuid.UUID
	SHA       string
	CreatedAt time.Time
}

// MergeResult is what FinishMerge records.
type MergeResult struct {
	Strategy       string
	By             uuid.UUID
	DiffBaseSHA    string
	SourceSHA      string
	MergeCommitSHA string
}

var (
	ErrMergeRequestNotFound = errors.New("merge request not found")
	// ErrMergeRequestExists: another open merge request has the same
	// source and target branch.
	ErrMergeRequestExists = errors.New("an open merge request for these branches exists")
	// ErrMergeRequestState: the merge request is not in the state the
	// change needs.
	ErrMergeRequestState = errors.New("merge request is in another state")
)

// MRStore keeps merge requests and approvals. *PostgresStore is the real one.
type MRStore interface {
	// CreateMergeRequest stores mr with the repository's next number and
	// returns it as stored. It writes the repository's row when missing,
	// like a grant does.
	CreateMergeRequest(ctx context.Context, row RepoRow, mr MergeRequest) (MergeRequest, error)
	GetMergeRequest(ctx context.Context, repoID uuid.UUID, number int) (MergeRequest, error)
	// ListMergeRequests returns up to limit merge requests numbered below
	// before (0: from the newest), newest first; state "" means any.
	ListMergeRequests(ctx context.Context, repoID uuid.UUID, state string, before, limit int) ([]MergeRequest, error)
	// EditMergeRequest changes the title and description that are not nil.
	EditMergeRequest(ctx context.Context, id uuid.UUID, title, description *string) (MergeRequest, error)
	// SetMergeRequestState closes or reopens: from must be the current
	// state (ErrMergeRequestState otherwise).
	SetMergeRequestState(ctx context.Context, id uuid.UUID, from, to string, by uuid.UUID) (MergeRequest, error)
	// StartMerge records a merge about to be asked of git-svc, with the
	// merge base its diff is measured from; only for an open merge request.
	StartMerge(ctx context.Context, id uuid.UUID, sha string, by uuid.UUID, strategy, diffBase string) error
	// FinishMerge marks an open merge request merged. If it is no longer
	// open, it changes nothing. Either way it returns the stored row.
	FinishMerge(ctx context.Context, id uuid.UUID, res MergeResult) (MergeRequest, error)
	// ClearMerge forgets a merge git-svc refused.
	ClearMerge(ctx context.Context, id uuid.UUID) error

	ListApprovals(ctx context.Context, mrID uuid.UUID) ([]Approval, error)
	// Approve records or moves the user's approval to sha.
	Approve(ctx context.Context, mrID, userID uuid.UUID, sha string) error
	// Unapprove withdraws it; no approval is not an error.
	Unapprove(ctx context.Context, mrID, userID uuid.UUID) error
}

const mrColumns = `id, repo_id, number, title, description, state, author_id, source_branch, target_branch,
	merging_sha, merging_by, merging_strategy,
	merge_strategy, merged_by, merged_at, diff_base_sha, source_sha, merge_commit_sha,
	closed_by, closed_at, created_at, updated_at`

func scanMergeRequest(row pgx.Row) (MergeRequest, error) {
	var mr MergeRequest
	var mergingSHA, mergingStrategy, mergeStrategy, diffBase, source, commit *string
	var mergingBy, mergedBy, closedBy *uuid.UUID
	err := row.Scan(&mr.ID, &mr.RepoID, &mr.Number, &mr.Title, &mr.Description, &mr.State, &mr.AuthorID,
		&mr.SourceBranch, &mr.TargetBranch,
		&mergingSHA, &mergingBy, &mergingStrategy,
		&mergeStrategy, &mergedBy, &mr.MergedAt, &diffBase, &source, &commit,
		&closedBy, &mr.ClosedAt, &mr.CreatedAt, &mr.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return MergeRequest{}, ErrMergeRequestNotFound
	}
	if err != nil {
		return MergeRequest{}, err
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	id := func(p *uuid.UUID) uuid.UUID {
		if p == nil {
			return uuid.Nil
		}
		return *p
	}
	mr.MergingSHA, mr.MergingBy, mr.MergingStrategy = str(mergingSHA), id(mergingBy), str(mergingStrategy)
	mr.MergeStrategy, mr.MergedBy = str(mergeStrategy), id(mergedBy)
	mr.DiffBaseSHA, mr.SourceSHA, mr.MergeCommitSHA = str(diffBase), str(source), str(commit)
	mr.ClosedBy = id(closedBy)
	return mr, nil
}

func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (s *PostgresStore) CreateMergeRequest(ctx context.Context, row RepoRow, mr MergeRequest) (MergeRequest, error) {
	row.Visibility = VisibilityPrivate
	var out MergeRequest
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, row); err != nil {
			return err
		}
		var number int
		if err := tx.QueryRow(ctx, `
			UPDATE dash_api.repositories SET mr_seq = mr_seq + 1 WHERE repo_id = $1 RETURNING mr_seq`,
			row.ID).Scan(&number); err != nil {
			return err
		}
		var err error
		out, err = scanMergeRequest(tx.QueryRow(ctx, `
			INSERT INTO dash_api.merge_requests
				(id, repo_id, number, title, description, author_id, source_branch, target_branch)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING `+mrColumns,
			mr.ID, row.ID, number, mr.Title, mr.Description, mr.AuthorID, mr.SourceBranch, mr.TargetBranch))
		return err
	})
	switch {
	case isUniqueViolation(err):
		return MergeRequest{}, ErrMergeRequestExists
	case err != nil:
		return MergeRequest{}, fmt.Errorf("create merge request: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) GetMergeRequest(ctx context.Context, repoID uuid.UUID, number int) (MergeRequest, error) {
	mr, err := scanMergeRequest(s.db.QueryRow(ctx, `
		SELECT `+mrColumns+` FROM dash_api.merge_requests WHERE repo_id = $1 AND number = $2`, repoID, number))
	if err != nil && !errors.Is(err, ErrMergeRequestNotFound) {
		return MergeRequest{}, fmt.Errorf("get merge request: %w", err)
	}
	return mr, err
}

func (s *PostgresStore) ListMergeRequests(ctx context.Context, repoID uuid.UUID, state string, before, limit int) ([]MergeRequest, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+mrColumns+` FROM dash_api.merge_requests
		WHERE repo_id = $1 AND ($2 = '' OR state = $2) AND ($3 = 0 OR number < $3)
		ORDER BY number DESC
		LIMIT $4`, repoID, state, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list merge requests: %w", err)
	}
	defer rows.Close()
	var out []MergeRequest
	for rows.Next() {
		mr, err := scanMergeRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("list merge requests: %w", err)
		}
		out = append(out, mr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list merge requests: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) EditMergeRequest(ctx context.Context, id uuid.UUID, title, description *string) (MergeRequest, error) {
	mr, err := scanMergeRequest(s.db.QueryRow(ctx, `
		UPDATE dash_api.merge_requests
		SET title = COALESCE($2, title), description = COALESCE($3, description), updated_at = now()
		WHERE id = $1
		RETURNING `+mrColumns, id, title, description))
	if err != nil && !errors.Is(err, ErrMergeRequestNotFound) {
		return MergeRequest{}, fmt.Errorf("edit merge request: %w", err)
	}
	return mr, err
}

func (s *PostgresStore) SetMergeRequestState(ctx context.Context, id uuid.UUID, from, to string, by uuid.UUID) (MergeRequest, error) {
	var closedBy *uuid.UUID
	if to == mrClosed {
		closedBy = &by
	}
	mr, err := scanMergeRequest(s.db.QueryRow(ctx, `
		UPDATE dash_api.merge_requests
		SET state = $3, closed_by = $4, closed_at = CASE WHEN $3 = 'closed' THEN now() END, updated_at = now()
		WHERE id = $1 AND state = $2
		RETURNING `+mrColumns, id, from, to, closedBy))
	switch {
	case errors.Is(err, ErrMergeRequestNotFound):
		return MergeRequest{}, ErrMergeRequestState
	case isUniqueViolation(err):
		return MergeRequest{}, ErrMergeRequestExists
	case err != nil:
		return MergeRequest{}, fmt.Errorf("set merge request state: %w", err)
	}
	return mr, nil
}

func (s *PostgresStore) StartMerge(ctx context.Context, id uuid.UUID, sha string, by uuid.UUID, strategy, diffBase string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE dash_api.merge_requests
		SET merging_sha = $2, merging_by = $3, merging_strategy = $4, diff_base_sha = $5
		WHERE id = $1 AND state = 'open'`, id, sha, by, strategy, diffBase)
	if err != nil {
		return fmt.Errorf("start merge: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrMergeRequestState
	}
	return nil
}

func (s *PostgresStore) FinishMerge(ctx context.Context, id uuid.UUID, res MergeResult) (MergeRequest, error) {
	// An empty DiffBaseSHA keeps the one StartMerge stored.
	_, err := s.db.Exec(ctx, `
		UPDATE dash_api.merge_requests
		SET state = 'merged', merge_strategy = $2, merged_by = $3, merged_at = now(),
			diff_base_sha = COALESCE(NULLIF($4, ''), diff_base_sha), source_sha = $5,
			merge_commit_sha = NULLIF($6, ''),
			merging_sha = NULL, merging_by = NULL, merging_strategy = NULL, updated_at = now()
		WHERE id = $1 AND state = 'open'`,
		id, res.Strategy, res.By, res.DiffBaseSHA, res.SourceSHA, res.MergeCommitSHA)
	if err != nil {
		return MergeRequest{}, fmt.Errorf("finish merge: %w", err)
	}
	mr, err := scanMergeRequest(s.db.QueryRow(ctx, `SELECT `+mrColumns+` FROM dash_api.merge_requests WHERE id = $1`, id))
	if err != nil && !errors.Is(err, ErrMergeRequestNotFound) {
		return MergeRequest{}, fmt.Errorf("finish merge: %w", err)
	}
	return mr, err
}

func (s *PostgresStore) ClearMerge(ctx context.Context, id uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `
		UPDATE dash_api.merge_requests
		SET merging_sha = NULL, merging_by = NULL, merging_strategy = NULL
		WHERE id = $1`, id); err != nil {
		return fmt.Errorf("clear merge: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListApprovals(ctx context.Context, mrID uuid.UUID) ([]Approval, error) {
	rows, err := s.db.Query(ctx, `
		SELECT user_id, sha, created_at FROM dash_api.merge_request_approvals
		WHERE merge_request_id = $1 ORDER BY created_at, user_id`, mrID)
	if err != nil {
		return nil, fmt.Errorf("list approvals: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Approval, error) {
		var a Approval
		err := row.Scan(&a.UserID, &a.SHA, &a.CreatedAt)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("list approvals: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) Approve(ctx context.Context, mrID, userID uuid.UUID, sha string) error {
	if _, err := s.db.Exec(ctx, `
		INSERT INTO dash_api.merge_request_approvals (merge_request_id, user_id, sha)
		VALUES ($1, $2, $3)
		ON CONFLICT (merge_request_id, user_id) DO UPDATE SET sha = EXCLUDED.sha, created_at = now()`,
		mrID, userID, sha); err != nil {
		return fmt.Errorf("approve: %w", err)
	}
	return nil
}

func (s *PostgresStore) Unapprove(ctx context.Context, mrID, userID uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `
		DELETE FROM dash_api.merge_request_approvals WHERE merge_request_id = $1 AND user_id = $2`,
		mrID, userID); err != nil {
		return fmt.Errorf("unapprove: %w", err)
	}
	return nil
}
