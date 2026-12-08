package dashapi

import (
	"context"
	"errors"
	"fmt"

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

// ParseVisibility reads a visibility of the contract.
func ParseVisibility(s string) (Visibility, bool) {
	switch v := Visibility(s); v {
	case VisibilityPrivate, VisibilityInternal:
		return v, true
	}
	return "", false
}

// RepoAccess is what dash_api says about one caller and one repository:
// the visibility (private when there is no row) and the highest grant to
// the user or to one of their teams (LevelNone when there is none).
type RepoAccess struct {
	Visibility Visibility
	Grant      Level
}

// Level is the caller's level from dash_api alone: the grant, or read for
// an internal repository, whichever is higher. The owner's maintain is
// Access.Level's.
func (ra RepoAccess) Level() Level {
	if ra.Visibility == VisibilityInternal {
		return max(ra.Grant, LevelRead)
	}
	return ra.Grant
}

// ReadableRow is one row of ListReadable with the caller's highest grant on
// it, so the list can tell the caller their level without another query.
type ReadableRow struct {
	RepoRow
	Grant Level
}

// Subject is who a grant is for: exactly one of UserID and TeamID is set.
type Subject struct {
	UserID uuid.UUID
	TeamID uuid.UUID
}

// Grant is one row of dash_api.repository_grants.
type Grant struct {
	Subject
	Level     Level
	GrantedBy uuid.UUID
}

// ErrGrantNotFound: DeleteGrant found no grant for the subject.
var ErrGrantNotFound = errors.New("grant not found")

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
	AccessReader
	ListReadable(ctx context.Context, q ReadableQuery) ([]ReadableRow, error)
	// Visibilities returns each repository's visibility; one without a row
	// is private.
	Visibilities(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]Visibility, error)
	// PutRepository records a repository git-svc has just created. A row
	// left by a deleted repository with the same owner and name is replaced:
	// git-svc is the source of truth, and the old row's grants go with it.
	PutRepository(ctx context.Context, row RepoRow) error
	// DeleteRepository drops the row and its grants. No row is not an error.
	DeleteRepository(ctx context.Context, repoID uuid.UUID) error

	// SetVisibility sets row.Visibility, writing the row first when there is
	// none (a stale row with the same owner and name is replaced, as in
	// PutRepository).
	SetVisibility(ctx context.Context, row RepoRow) error
	// ListGrants returns every grant on the repository, in no order.
	ListGrants(ctx context.Context, repoID uuid.UUID) ([]Grant, error)
	// PutGrant adds the grant or changes its level, and reports whether it
	// was added. A repository without a row gets one first, private, so a
	// grant never opens anything else.
	PutGrant(ctx context.Context, row RepoRow, g Grant) (created bool, err error)
	// DeleteGrant removes the subject's grant on the repository, or returns
	// ErrGrantNotFound.
	DeleteGrant(ctx context.Context, repoID uuid.UUID, s Subject) error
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

// grantedSQL is true when the user (@user_id) or one of their teams
// (@team_ids) has a grant on r. The access rule is in two places, RepoAccess (with Level) and
// ListReadable; both use this, and TestPostgresListMatchesLevel keeps them in
// step.
const grantedSQL = `g.repo_id = r.repo_id AND (g.user_id = @user_id OR g.team_id = ANY(@team_ids::uuid[]))`

func (s *PostgresStore) RepoAccess(ctx context.Context, repoID, userID uuid.UUID, teamIDs []uuid.UUID) (RepoAccess, error) {
	var vis Visibility
	var grant int
	err := s.db.QueryRow(ctx, `
		SELECT r.visibility,
		       COALESCE((SELECT max(`+levelSQL+`) FROM dash_api.repository_grants g WHERE `+grantedSQL+`), 0)
		FROM dash_api.repositories r
		WHERE r.repo_id = @repo_id`, pgx.StrictNamedArgs{
		"repo_id": repoID, "user_id": userID, "team_ids": uuidStrings(teamIDs),
	}).Scan(&vis, &grant)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No row: private, and there can be no grants (they reference it).
		return RepoAccess{Visibility: VisibilityPrivate, Grant: LevelNone}, nil
	case err != nil:
		return RepoAccess{}, fmt.Errorf("repository access: %w", err)
	}
	return RepoAccess{Visibility: vis, Grant: Level(grant)}, nil
}

func (s *PostgresStore) ListReadable(ctx context.Context, q ReadableQuery) ([]ReadableRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT r.repo_id, r.owner_id, r.lower_name, r.visibility,
		       COALESCE((SELECT max(`+levelSQL+`) FROM dash_api.repository_grants g WHERE `+grantedSQL+`), 0)
		FROM dash_api.repositories r
		WHERE r.owner_id = @owner_id AND r.lower_name > @after
		  AND (r.visibility = 'internal'
		       OR EXISTS (SELECT 1 FROM dash_api.repository_grants g WHERE `+grantedSQL+`))
		ORDER BY r.lower_name
		LIMIT @limit`, pgx.StrictNamedArgs{
		"owner_id": q.OwnerID, "after": q.After, "limit": q.Limit,
		"user_id": q.UserID, "team_ids": uuidStrings(q.TeamIDs),
	})
	if err != nil {
		return nil, fmt.Errorf("list readable repositories: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReadableRow, error) {
		var r ReadableRow
		var grant int
		err := row.Scan(&r.ID, &r.OwnerID, &r.LowerName, &r.Visibility, &grant)
		r.Grant = Level(grant)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("list readable repositories: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) Visibilities(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]Visibility, error) {
	out := make(map[uuid.UUID]Visibility, len(repoIDs))
	for _, id := range repoIDs {
		out[id] = VisibilityPrivate
	}
	if len(repoIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT repo_id, visibility FROM dash_api.repositories WHERE repo_id = ANY($1::uuid[])`,
		uuidStrings(repoIDs))
	if err != nil {
		return nil, fmt.Errorf("repository visibility: %w", err)
	}
	var id uuid.UUID
	var vis Visibility
	_, err = pgx.ForEachRow(rows, []any{&id, &vis}, func() error {
		out[id] = vis
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("repository visibility: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) PutRepository(ctx context.Context, row RepoRow) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return ensureRow(ctx, tx, row) }); err != nil {
		return fmt.Errorf("put repository: %w", err)
	}
	return nil
}

// ensureRow writes the repository's row unless it exists, first dropping a
// stale row with the same owner and name (and, by cascade, its grants).
//
// A PATCH or grant racing with DELETE of the same repository can write the
// row back after DELETE dropped it. That row is harmless: repository ids are
// never reused, listReadable skips rows git-svc does not know, and a new
// repository with the same name replaces it here.
func ensureRow(ctx context.Context, tx pgx.Tx, row RepoRow) error {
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
}

func (s *PostgresStore) DeleteRepository(ctx context.Context, repoID uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM dash_api.repositories WHERE repo_id = $1`, repoID); err != nil {
		return fmt.Errorf("delete repository: %w", err)
	}
	return nil
}

func (s *PostgresStore) SetVisibility(ctx context.Context, row RepoRow) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, row); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE dash_api.repositories SET visibility = $2, updated_at = now()
			WHERE repo_id = $1 AND visibility <> $2`, row.ID, row.Visibility)
		return err
	})
	if err != nil {
		return fmt.Errorf("set visibility: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListGrants(ctx context.Context, repoID uuid.UUID) ([]Grant, error) {
	rows, err := s.db.Query(ctx, `
		SELECT user_id, team_id, level, granted_by
		FROM dash_api.repository_grants WHERE repo_id = $1`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Grant, error) {
		var g Grant
		var user, team uuid.NullUUID
		var level string
		if err := row.Scan(&user, &team, &level, &g.GrantedBy); err != nil {
			return Grant{}, err
		}
		g.UserID, g.TeamID = user.UUID, team.UUID
		var ok bool
		if g.Level, ok = ParseLevel(level); !ok {
			return Grant{}, fmt.Errorf("unknown grant level %q", level)
		}
		return g, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) PutGrant(ctx context.Context, row RepoRow, g Grant) (bool, error) {
	col, subject, err := subjectColumn(g.Subject)
	if err != nil {
		return false, err
	}
	row.Visibility = VisibilityPrivate
	newID := uuid.Must(uuid.NewV7())
	var id uuid.UUID
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, row); err != nil {
			return err
		}
		// col is user_id or team_id, never input. On a conflict the old id
		// comes back, which is how an update is told from an insert.
		return tx.QueryRow(ctx, `
			INSERT INTO dash_api.repository_grants (id, repo_id, `+col+`, level, granted_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (repo_id, `+col+`) WHERE `+col+` IS NOT NULL
			DO UPDATE SET level = EXCLUDED.level, granted_by = EXCLUDED.granted_by
			RETURNING id`,
			newID, row.ID, subject, g.Level.String(), g.GrantedBy).Scan(&id)
	})
	if err != nil {
		return false, fmt.Errorf("put grant: %w", err)
	}
	return id == newID, nil
}

func (s *PostgresStore) DeleteGrant(ctx context.Context, repoID uuid.UUID, sub Subject) error {
	col, subject, err := subjectColumn(sub)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
		DELETE FROM dash_api.repository_grants WHERE repo_id = $1 AND `+col+` = $2`, repoID, subject)
	if err != nil {
		return fmt.Errorf("delete grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrGrantNotFound
	}
	return nil
}

// subjectColumn names the grant column a subject is stored in.
func subjectColumn(s Subject) (string, uuid.UUID, error) {
	switch {
	case s.UserID != uuid.Nil && s.TeamID == uuid.Nil:
		return "user_id", s.UserID, nil
	case s.TeamID != uuid.Nil && s.UserID == uuid.Nil:
		return "team_id", s.TeamID, nil
	}
	return "", uuid.Nil, errors.New("a grant is for exactly one user or one team")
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
