package dashapi

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// storeDB connects to TEST_POSTGRES_DSN (with migrations 012 and 014
// applied), or skips the test. Each test uses owners of its own and deletes
// their rows.
func storeDB(t *testing.T) (*PostgresStore, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set")
	}
	db, err := database.NewPostgresPool(context.Background(), dsn, 10)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(db.Close)
	return NewPostgresStore(db), db
}

// pgFixture writes rows and grants straight into dash_api and removes them
// after the test.
type pgFixture struct {
	t     *testing.T
	store *PostgresStore
	db    *pgxpool.Pool
	owner uuid.UUID
}

func newPGFixture(t *testing.T) *pgFixture {
	store, db := storeDB(t)
	f := &pgFixture{t: t, store: store, db: db, owner: uuid.Must(uuid.NewV7())}
	t.Cleanup(func() {
		_, _ = db.Exec(context.Background(), `DELETE FROM dash_api.repositories WHERE owner_id = $1`, f.owner)
	})
	return f
}

func (f *pgFixture) repo(name string, vis Visibility) uuid.UUID {
	f.t.Helper()
	id := uuid.Must(uuid.NewV7())
	if err := f.store.PutRepository(f.t.Context(), RepoRow{ID: id, OwnerID: f.owner, LowerName: name, Visibility: VisibilityPrivate}); err != nil {
		f.t.Fatal(err)
	}
	if vis != VisibilityPrivate {
		if _, err := f.db.Exec(f.t.Context(), `UPDATE dash_api.repositories SET visibility = $2 WHERE repo_id = $1`, id, vis); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}

func (f *pgFixture) grant(repoID, userID, teamID uuid.UUID, level string) {
	f.t.Helper()
	var u, tm any
	if userID != uuid.Nil {
		u = userID
	}
	if teamID != uuid.Nil {
		tm = teamID
	}
	if _, err := f.db.Exec(f.t.Context(), `
		INSERT INTO dash_api.repository_grants (id, repo_id, user_id, team_id, level, granted_by)
		VALUES ($1, $2, $3, $4, $5, $6)`, uuid.Must(uuid.NewV7()), repoID, u, tm, level, f.owner); err != nil {
		f.t.Fatal(err)
	}
}

// Every grant level maps to its Level, the highest grant wins, and a
// repository without a row is private with no grant.
func TestPostgresRepoAccess(t *testing.T) {
	f := newPGFixture(t)
	user, team := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())

	ra, err := f.store.RepoAccess(t.Context(), uuid.Must(uuid.NewV7()), user, nil)
	if err != nil || ra != (RepoAccess{Visibility: VisibilityPrivate, Grant: LevelNone}) {
		t.Fatalf("no row: %+v, %v", ra, err)
	}
	for _, c := range []struct {
		level string
		want  Level
	}{{"read", LevelRead}, {"write", LevelWrite}, {"maintain", LevelMaintain}} {
		id := f.repo("level-"+c.level, VisibilityPrivate)
		f.grant(id, user, uuid.Nil, c.level)
		if ra, err := f.store.RepoAccess(t.Context(), id, user, nil); err != nil || ra.Grant != c.want {
			t.Errorf("%s: %+v, %v", c.level, ra, err)
		}
	}

	id := f.repo("highest", VisibilityInternal)
	f.grant(id, user, uuid.Nil, "read")
	f.grant(id, uuid.Nil, team, "write")
	ra, err = f.store.RepoAccess(t.Context(), id, user, []uuid.UUID{team})
	if err != nil || ra != (RepoAccess{Visibility: VisibilityInternal, Grant: LevelWrite}) {
		t.Fatalf("highest: %+v, %v", ra, err)
	}
	if ra, _ := f.store.RepoAccess(t.Context(), id, uuid.Must(uuid.NewV7()), nil); ra.Grant != LevelNone {
		t.Fatalf("stranger's grant = %v", ra.Grant)
	}
}

// ListReadable and Access.Level apply the same rule: a row is listed for a
// user exactly when Level gives them at least read.
func TestPostgresListMatchesLevel(t *testing.T) {
	f := newPGFixture(t)
	team := uuid.Must(uuid.NewV7())
	users := []uuid.UUID{uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())}
	teams := staticTeams{users[1]: {team}}

	ids := map[string]uuid.UUID{
		"a-private":  f.repo("a-private", VisibilityPrivate),
		"b-internal": f.repo("b-internal", VisibilityInternal),
		"c-direct":   f.repo("c-direct", VisibilityPrivate),
		"d-team":     f.repo("d-team", VisibilityPrivate),
		"e-other":    f.repo("e-other", VisibilityPrivate),
	}
	f.grant(ids["c-direct"], users[0], uuid.Nil, "write")
	f.grant(ids["d-team"], uuid.Nil, team, "read")
	f.grant(ids["e-other"], uuid.Nil, uuid.Must(uuid.NewV7()), "maintain")

	a := NewAccess(f.store, teams)
	for _, u := range users {
		tids, _ := teamIDs(t.Context(), teams, u)
		rows, err := f.store.ListReadable(t.Context(), ReadableQuery{OwnerID: f.owner, UserID: u, TeamIDs: tids, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var listed, readable []string
		levels := map[string]Level{}
		for _, r := range rows {
			listed = append(listed, r.LowerName)
			levels[r.LowerName] = RepoAccess{Visibility: r.Visibility, Grant: r.Grant}.Level()
		}
		for name, id := range ids {
			l, err := a.Level(t.Context(), u, id, f.owner)
			if err != nil {
				t.Fatal(err)
			}
			if l >= LevelRead {
				readable = append(readable, name)
				// The list's level is the one Repository.permission shows.
				if levels[name] != l {
					t.Errorf("user %d, %s: list level %v, Level %v", slices.Index(users, u), name, levels[name], l)
				}
			}
		}
		slices.Sort(readable)
		if !slices.Equal(listed, readable) {
			t.Errorf("user %d: listed %v, Level says %v", slices.Index(users, u), listed, readable)
		}
	}

	// Paging: after a name, at most limit, in name order.
	rows, err := f.store.ListReadable(t.Context(), ReadableQuery{OwnerID: f.owner, UserID: users[0], After: "b-internal", Limit: 1})
	if err != nil || len(rows) != 1 || rows[0].LowerName != "c-direct" {
		t.Fatalf("page after b-internal = %+v, %v", rows, err)
	}
}

// ListReadable sorts and pages names byte-wise, as git-svc sorts the
// owner's own list (lower(name) COLLATE "C"), whatever the database's
// collation. Under en_US these names would sort a1 aa a_b ab a-c a.d.
func TestPostgresListSortsLikeGitSvc(t *testing.T) {
	f := newPGFixture(t)
	want := []string{"a-c", "a.d", "a1", "a_b", "aa", "ab"}
	for _, i := range []int{4, 2, 5, 0, 3, 1} {
		f.repo(want[i], VisibilityInternal)
	}
	user := uuid.Must(uuid.NewV7())

	var got []string
	after := ""
	for range len(want) + 1 {
		rows, err := f.store.ListReadable(t.Context(), ReadableQuery{OwnerID: f.owner, UserID: user, After: after, Limit: 4})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			got = append(got, r.LowerName)
		}
		after = rows[len(rows)-1].LowerName
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
}

// PutRepository replaces a stale row with the same owner and name, grants
// included, and is idempotent; DeleteRepository cascades to grants.
func TestPostgresPutAndDeleteRepository(t *testing.T) {
	f := newPGFixture(t)
	user := uuid.Must(uuid.NewV7())
	old := f.repo("app", VisibilityInternal)
	f.grant(old, user, uuid.Nil, "write")

	fresh := RepoRow{ID: uuid.Must(uuid.NewV7()), OwnerID: f.owner, LowerName: "app", Visibility: VisibilityPrivate}
	for range 2 {
		if err := f.store.PutRepository(t.Context(), fresh); err != nil {
			t.Fatal(err)
		}
	}
	if ra, _ := f.store.RepoAccess(t.Context(), old, user, nil); ra.Visibility != VisibilityPrivate || ra.Grant != LevelNone {
		t.Fatalf("old row survived: %+v", ra)
	}
	var grants int
	if err := f.db.QueryRow(t.Context(), `SELECT count(*) FROM dash_api.repository_grants WHERE repo_id = $1`, old).Scan(&grants); err != nil || grants != 0 {
		t.Fatalf("old grants = %d, %v", grants, err)
	}

	f.grant(fresh.ID, user, uuid.Nil, "read")
	if err := f.store.DeleteRepository(t.Context(), fresh.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteRepository(t.Context(), fresh.ID); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if err := f.db.QueryRow(t.Context(), `SELECT count(*) FROM dash_api.repository_grants WHERE repo_id = $1`, fresh.ID).Scan(&grants); err != nil || grants != 0 {
		t.Fatalf("grants after delete = %d, %v", grants, err)
	}

	// The schema refuses what the rule cannot read.
	for _, sql := range []string{
		`INSERT INTO dash_api.repositories (repo_id, owner_id, lower_name, visibility) VALUES (gen_random_uuid(), $1, 'x', 'public')`,
		`INSERT INTO dash_api.repositories (repo_id, owner_id, lower_name) VALUES (gen_random_uuid(), $1, 'Upper')`,
	} {
		if _, err := f.db.Exec(t.Context(), sql, f.owner); err == nil {
			t.Errorf("accepted: %s", sql)
		}
	}
}

// SetVisibility writes a missing row and replaces a stale one; Visibilities
// says private for a repository without a row.
func TestPostgresSetVisibility(t *testing.T) {
	f := newPGFixture(t)
	user := uuid.Must(uuid.NewV7())
	stale := f.repo("app", VisibilityInternal)
	f.grant(stale, user, uuid.Nil, "write")

	fresh := RepoRow{ID: uuid.Must(uuid.NewV7()), OwnerID: f.owner, LowerName: "app", Visibility: VisibilityInternal}
	if err := f.store.SetVisibility(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	missing := uuid.Must(uuid.NewV7())
	vis, err := f.store.Visibilities(t.Context(), []uuid.UUID{fresh.ID, stale, missing})
	if err != nil {
		t.Fatal(err)
	}
	if vis[fresh.ID] != VisibilityInternal || vis[stale] != VisibilityPrivate || vis[missing] != VisibilityPrivate || len(vis) != 3 {
		t.Fatalf("visibilities = %v", vis)
	}
	if ra, _ := f.store.RepoAccess(t.Context(), fresh.ID, user, nil); ra.Grant != LevelNone {
		t.Fatalf("stale grant carried over: %+v", ra)
	}

	fresh.Visibility = VisibilityPrivate
	for range 2 {
		if err := f.store.SetVisibility(t.Context(), fresh); err != nil {
			t.Fatal(err)
		}
	}
	if vis, _ := f.store.Visibilities(t.Context(), []uuid.UUID{fresh.ID}); vis[fresh.ID] != VisibilityPrivate {
		t.Fatalf("after private: %v", vis)
	}
	if vis, err := f.store.Visibilities(t.Context(), nil); err != nil || len(vis) != 0 {
		t.Fatalf("no ids: %v, %v", vis, err)
	}
}

// PutGrant adds or changes a grant, writing a private row first;
// ListGrants and DeleteGrant see what it wrote.
func TestPostgresGrants(t *testing.T) {
	f := newPGFixture(t)
	user, team, admin, other := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	row := RepoRow{ID: uuid.Must(uuid.NewV7()), OwnerID: f.owner, LowerName: "svc", Visibility: VisibilityInternal}

	put := func(g Grant) bool {
		t.Helper()
		created, err := f.store.PutGrant(t.Context(), row, g)
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	if !put(Grant{Subject: Subject{UserID: user}, Level: LevelRead, GrantedBy: f.owner}) {
		t.Fatal("first grant not created")
	}
	// The row came with it, private whatever the caller passed.
	if vis, _ := f.store.Visibilities(t.Context(), []uuid.UUID{row.ID}); vis[row.ID] != VisibilityPrivate {
		t.Fatalf("row = %v", vis)
	}
	if put(Grant{Subject: Subject{UserID: user}, Level: LevelMaintain, GrantedBy: admin}) {
		t.Fatal("second put created a grant")
	}
	if !put(Grant{Subject: Subject{TeamID: team}, Level: LevelWrite, GrantedBy: f.owner}) {
		t.Fatal("team grant not created")
	}

	grants, err := f.store.ListGrants(t.Context(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(grants, func(a, b Grant) int { return int(a.Level) - int(b.Level) })
	want := []Grant{
		{Subject: Subject{TeamID: team}, Level: LevelWrite, GrantedBy: f.owner},
		{Subject: Subject{UserID: user}, Level: LevelMaintain, GrantedBy: admin},
	}
	if !slices.Equal(grants, want) {
		t.Fatalf("grants = %+v", grants)
	}
	if ra, _ := f.store.RepoAccess(t.Context(), row.ID, user, nil); ra.Grant != LevelMaintain {
		t.Fatalf("access = %+v", ra)
	}

	if err := f.store.DeleteGrant(t.Context(), row.ID, Subject{UserID: user}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteGrant(t.Context(), row.ID, Subject{UserID: user}); !errors.Is(err, ErrGrantNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	// A user id is not a team id.
	if err := f.store.DeleteGrant(t.Context(), row.ID, Subject{UserID: team}); !errors.Is(err, ErrGrantNotFound) {
		t.Fatalf("team id as user: %v", err)
	}
	if err := f.store.DeleteGrant(t.Context(), row.ID, Subject{TeamID: team}); err != nil {
		t.Fatal(err)
	}
	if grants, err := f.store.ListGrants(t.Context(), row.ID); err != nil || len(grants) != 0 {
		t.Fatalf("grants after delete = %+v, %v", grants, err)
	}

	for _, s := range []Subject{{}, {UserID: user, TeamID: other}} {
		if _, err := f.store.PutGrant(t.Context(), row, Grant{Subject: s, Level: LevelRead, GrantedBy: f.owner}); err == nil {
			t.Errorf("PutGrant(%+v): no error", s)
		}
		if err := f.store.DeleteGrant(t.Context(), row.ID, s); err == nil || errors.Is(err, ErrGrantNotFound) {
			t.Errorf("DeleteGrant(%+v) = %v", s, err)
		}
	}
}

// staticTeams is a TeamReader from a map of user to team ids.
type staticTeams map[uuid.UUID][]uuid.UUID

func (s staticTeams) UserTeams(_ context.Context, userID uuid.UUID) ([]authsvc.UserTeam, error) {
	var out []authsvc.UserTeam
	for _, id := range s[userID] {
		out = append(out, authsvc.UserTeam{TeamID: id})
	}
	return out, nil
}
