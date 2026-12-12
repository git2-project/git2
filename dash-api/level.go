package dashapi

import (
	"context"
	"fmt"
	"slices"

	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/google/uuid"
)

// Level is a user's permission level on a repository. A higher level
// includes everything below it (docs/design/repo-access-v0.md).
type Level int

const (
	LevelNone Level = iota
	LevelRead
	LevelWrite
	LevelMaintain
)

func (l Level) String() string {
	switch l {
	case LevelRead:
		return "read"
	case LevelWrite:
		return "write"
	case LevelMaintain:
		return "maintain"
	default:
		return "none"
	}
}

// ParseLevel reads a level of the contract and of repository_grants.level;
// "none" is not one.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "read":
		return LevelRead, true
	case "write":
		return LevelWrite, true
	case "maintain":
		return LevelMaintain, true
	}
	return LevelNone, false
}

// CapByScopes lowers a level to what the caller's personal access token
// allows (repo-access v0, decision 3; docs/design/pat-v0.md): a write token
// stops at write, a read token at read, so maintain actions (deleting a
// repository now; visibility, grants and CI secrets later) need a session.
// A session is not capped. It is exported so the gateway's Git route
// (#71) applies the very same cap.
func CapByScopes(ctx context.Context, l Level) Level {
	scopes, ok := authsvc.TokenScopes(ctx)
	if !ok {
		return l
	}
	if slices.Contains(scopes, authsvc.ScopeWrite) {
		return min(l, LevelWrite)
	}
	return min(l, LevelRead)
}

// AccessChecker returns a user's level on a repository. ownerID is the
// repository's owner as git-svc reports it. An error means the level could
// not be decided; callers answer 503 and never let the request through.
type AccessChecker interface {
	Level(ctx context.Context, userID, repoID, ownerID uuid.UUID) (Level, error)
}

// Access is the repository access rule of docs/design/repo-access-v0.md. A
// user's level is the highest of:
//
//  1. maintain for the owner;
//  2. a direct grant;
//  3. a grant to one of the user's teams;
//  4. read for an internal repository.
//
// A repository without a dash_api row is private. The gateway uses the same
// Access for Git routes, so the web and Git always agree.
type Access struct {
	store AccessReader
	teams TeamReader
}

// AccessReader is the one query Access needs. PostgresStore implements it;
// the gateway can build Access on its own pool, and tests fake one method.
type AccessReader interface {
	RepoAccess(ctx context.Context, repoID, userID uuid.UUID, teamIDs []uuid.UUID) (RepoAccess, error)
}

func NewAccess(store AccessReader, teams TeamReader) *Access {
	return &Access{store: store, teams: teams}
}

// Level costs two queries and no cache, so a revoked grant counts on the
// next request. An error means the level could not be decided.
//
// ownerID must be git-svc's owner of repoID: Level answers maintain when
// userID == ownerID without reading the store, so a caller that passes
// some other id hands out maintain. Take both ids from the same git-svc
// Repository, as dash-api does with repoIDs.
func (a *Access) Level(ctx context.Context, userID, repoID, ownerID uuid.UUID) (Level, error) {
	if userID == uuid.Nil {
		return LevelNone, nil
	}
	if userID == ownerID {
		return LevelMaintain, nil
	}
	teamIDs, err := teamIDs(ctx, a.teams, userID)
	if err != nil {
		return LevelNone, err
	}
	ra, err := a.store.RepoAccess(ctx, repoID, userID, teamIDs)
	if err != nil {
		return LevelNone, err
	}
	return ra.Level(), nil
}

// teamIDs lists the teams whose grants apply to the user. Grants of a team
// auth-svc deleted match nobody, so they are harmless.
func teamIDs(ctx context.Context, teams TeamReader, userID uuid.UUID) ([]uuid.UUID, error) {
	ts, err := teams.UserTeams(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("user teams: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.TeamID)
	}
	return ids, nil
}

// ownerOnly is the rule before repository access: the owner has maintain,
// everyone else nothing. NewHandler falls back to it when Deps.Access is
// nil, which only tests do.
type ownerOnly struct{}

func (ownerOnly) Level(_ context.Context, userID, _, ownerID uuid.UUID) (Level, error) {
	if userID != uuid.Nil && userID == ownerID {
		return LevelMaintain, nil
	}
	return LevelNone, nil
}
