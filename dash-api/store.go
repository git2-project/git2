package dashapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Visibility is who can read a repository besides its owner and grants
// (docs/design/repo-access-v0.md, "Visibility").
type Visibility string

const (
	VisibilityPrivate  Visibility = "private"
	VisibilityInternal Visibility = "internal"
)

// RepoRow is a repository's row in dash_api.repositories.
type RepoRow struct {
	ID         uuid.UUID
	OwnerID    uuid.UUID
	LowerName  string
	Visibility Visibility
}

// RepoAccess is what dash_api says about one caller and one repository:
// the visibility (private when there is no row) and the highest grant to
// the user or to one of their teams (LevelNone when there is none).
type RepoAccess struct {
	Visibility Visibility
	Grant      Level
}

// ReadableQuery asks for one owner's repositories that a user, who is not
// the owner, can read: internal ones and granted ones, sorted by lower_name,
// after After, at most Limit.
type ReadableQuery struct {
	OwnerID uuid.UUID
	UserID  uuid.UUID
	TeamIDs []uuid.UUID
	After   string
	Limit   int
}

// RepoStore is dash-api's own schema, dash_api (migration 012). *PostgresStore
// is the real one. Every method returns an error on a database fault, and
// callers answer 503: access fails closed.
type RepoStore interface {
	RepoAccess(ctx context.Context, repoID, userID uuid.UUID, teamIDs []uuid.UUID) (RepoAccess, error)
	ListReadable(ctx context.Context, q ReadableQuery) ([]RepoRow, error)
	// PutRepository records a repository git-svc has just created. A row
	// left by a deleted repository with the same owner and name is replaced:
	// git-svc is the source of truth, and the old row's grants go with it.
	PutRepository(ctx context.Context, row RepoRow) error
	// DeleteRepository drops the row and its grants. No row is not an error.
	DeleteRepository(ctx context.Context, repoID uuid.UUID) error
}

type PostgresStore struct {
	db *pgxpool.Pool
}

func NewPostgresStore(db *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{db: db}
}

// levelSQL turns repository_grants.level into a Level. It must match Level's
// order; TestPostgresRepoAccess checks every value.
const levelSQL = `CASE g.level WHEN 'read' THEN 1 WHEN 'write' THEN 2 WHEN 'maintain' THEN 3 ELSE 0 END`

// grantedSQL is true when the user ($u) or one of their teams ($t) has a
// grant on r. The access rule is in two places, RepoAccess (with Level) and
// ListReadable; both use this, and TestPostgresListMatchesLevel keeps them in
// step.
const grantedSQL = `g.repo_id = r.repo_id AND (g.user_id = $u OR g.team_id = ANY($t::uuid[]))`

func (s *PostgresStore) RepoAccess(ctx context.Context, repoID, userID uuid.UUID, teamIDs []uuid.UUID) (RepoAccess, error) {
	var vis Visibility
	var grant int
	err := s.db.QueryRow(ctx, bind(`
		SELECT r.visibility,
		       COALESCE((SELECT max(`+levelSQL+`) FROM dash_api.repository_grants g WHERE `+grantedSQL+`), 0)
		FROM dash_api.repositories r
		WHERE r.repo_id = $1`), repoID, userID, uuidStrings(teamIDs)).Scan(&vis, &grant)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No row: private, and there can be no grants (they reference it).
		return RepoAccess{Visibility: VisibilityPrivate, Grant: LevelNone}, nil
	case err != nil:
		return RepoAccess{}, fmt.Errorf("repository access: %w", err)
	}
	return RepoAccess{Visibility: vis, Grant: Level(grant)}, nil
}

func (s *PostgresStore) ListReadable(ctx context.Context, q ReadableQuery) ([]RepoRow, error) {
	rows, err := s.db.Query(ctx, bind(`
		SELECT r.repo_id, r.owner_id, r.lower_name, r.visibility
		FROM dash_api.repositories r
		WHERE r.owner_id = $1 AND r.lower_name > $4
		  AND (r.visibility = 'internal'
		       OR EXISTS (SELECT 1 FROM dash_api.repository_grants g WHERE `+grantedSQL+`))
		ORDER BY r.lower_name
		LIMIT $5`), q.OwnerID, q.UserID, uuidStrings(q.TeamIDs), q.After, q.Limit)
	if err != nil {
		return nil, fmt.Errorf("list readable repositories: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RepoRow, error) {
		var r RepoRow
		err := row.Scan(&r.ID, &r.OwnerID, &r.LowerName, &r.Visibility)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("list readable repositories: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) PutRepository(ctx context.Context, row RepoRow) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM dash_api.repositories
			WHERE owner_id = $1 AND lower_name = $2 AND repo_id <> $3`,
			row.OwnerID, row.LowerName, row.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO dash_api.repositories (repo_id, owner_id, lower_name, visibility)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (repo_id) DO NOTHING`,
			row.ID, row.OwnerID, row.LowerName, row.Visibility)
		return err
	})
	if err != nil {
		return fmt.Errorf("put repository: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteRepository(ctx context.Context, repoID uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM dash_api.repositories WHERE repo_id = $1`, repoID); err != nil {
		return fmt.Errorf("delete repository: %w", err)
	}
	return nil
}

// bind numbers grantedSQL's placeholders: $u is the user ($2) and $t the
// team ids ($3) in both queries above.
func bind(sql string) string {
	return strings.NewReplacer("$u", "$2", "$t", "$3").Replace(sql)
}

// uuidStrings passes ids as text[], cast to uuid[] in SQL; an empty slice is
// an empty array, never NULL, so ANY() is simply false.
func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.String())
	}
	return out
}
