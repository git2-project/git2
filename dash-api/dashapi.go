// Package dashapi is git2's Dash plane API (contracts/dash-api):
// repositories, code browsing, merge requests and pipelines. Repository
// content lives in git-svc (git.v1, contracts/git), pipelines in ci-svc
// (ci.v1, contracts/ci), users and teams in auth-svc; dash_api keeps
// access grants and merge requests. Neither git-svc, ci-svc nor the gateway
// checks repository access, so dash-api checks it on every call
// (docs/design/repo-access-v0.md).
package dashapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	authsvc "github.com/git2-project/git2/auth-svc"
	"github.com/git2-project/git2/internal/httpx"
	authjwt "github.com/git2-project/git2/internal/jwt"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// UserDirectory looks users up in auth-svc. *authsvc.PostgresStore is the
// real one; dash-api never reads auth_svc with SQL of its own.
type UserDirectory interface {
	// FindByUsername takes a lowercase username.
	FindByUsername(ctx context.Context, username string) (authsvc.User, error)
	FindByID(ctx context.Context, id uuid.UUID) (authsvc.User, error)
	// FindByEmail takes a lowercase email.
	FindByEmail(ctx context.Context, email string) (authsvc.User, error)
}

// TeamReader lists a user's teams in auth-svc, for team grants. It is all
// Access needs, so the gateway can pass the same.
type TeamReader interface {
	UserTeams(ctx context.Context, userID uuid.UUID) ([]authsvc.UserTeam, error)
}

// TeamDirectory adds the lookup by id that team grants are managed with.
// *authsvc.PostgresStore is the real one.
type TeamDirectory interface {
	TeamReader
	// FindTeam returns authsvc.ErrTeamNotFound for an unknown team.
	FindTeam(ctx context.Context, id uuid.UUID) (authsvc.Team, error)
}

type Deps struct {
	Users UserDirectory
	Teams TeamDirectory

	// git-svc's clients (git.v1). BundleService is left out on purpose:
	// only backup-svc may call it.
	Repos   gitv1.RepositoryServiceClient
	Refs    gitv1.RefServiceClient
	Commits gitv1.CommitServiceClient
	// Diffs and Operations back merge requests (git-svc v0.5.0).
	Diffs      gitv1.DiffServiceClient
	Operations gitv1.OperationServiceClient

	// Pipelines is ci-svc's PipelineService (ci.v1). Nil means the instance
	// has no CI: the pipeline routes answer 503.
	Pipelines civ1.PipelineServiceClient
	// Secrets is ci-svc's SecretService, for a repository's CI secrets
	// (FR-62). Nil means the instance has no CI: the secret routes answer
	// 503.
	Secrets civ1.SecretServiceClient

	// Store is dash-api's own schema, dash_api: visibility and grants.
	Store RepoStore
	// MergeRequests is dash_api's merge requests and approvals;
	// *PostgresStore is both.
	MergeRequests MRStore
	// Access decides a user's level on a repository; cmd/git2 passes
	// NewAccess(Store, Teams). Nil means only the owner may use a
	// repository, which only tests rely on.
	Access AccessChecker

	JWT   *authjwt.Manager
	Redis *redis.Client

	// ExternalURL is scheme://host[:port] without a trailing slash, for
	// clone URLs (config.Config.ExternalURL).
	ExternalURL string
}

type Handler struct {
	deps   Deps
	access AccessChecker
}

func NewHandler(deps Deps) (*Handler, error) {
	if deps.Users == nil || deps.Teams == nil || deps.Store == nil || deps.MergeRequests == nil ||
		deps.Repos == nil || deps.Refs == nil || deps.Commits == nil || deps.Diffs == nil || deps.Operations == nil ||
		deps.JWT == nil || deps.Redis == nil || deps.ExternalURL == "" {
		return nil, errors.New("dashapi: Users, Teams, Store, MergeRequests, Repos, Refs, Commits, Diffs, Operations, JWT, Redis and ExternalURL are required")
	}
	deps.ExternalURL = strings.TrimSuffix(deps.ExternalURL, "/")
	access := deps.Access
	if access == nil {
		access = ownerOnly{}
	}
	return &Handler{deps: deps, access: access}, nil
}

// Mount registers the Dash routes on r, which is mounted at /api.
func (h *Handler) Mount(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(authsvc.RequireAuth(h.deps.JWT, h.deps.Redis))

		r.Get("/repos", h.listRepositories)
		r.Post("/repos", h.createRepository)

		// Every route under a repository resolves it and checks the caller's
		// level first (resolveRepo); each route then names the level it needs.
		r.Route("/repos/{owner}/{repo}", func(r chi.Router) {
			r.Use(h.resolveRepo)
			read, write, maintain := requireLevel(LevelRead), requireLevel(LevelWrite), requireLevel(LevelMaintain)

			r.With(read).Get("/", h.getRepository)
			r.With(maintain).Patch("/", h.updateRepository)
			r.With(maintain).Delete("/", h.deleteRepository)

			r.With(read).Get("/access", h.getAccess)
			r.With(maintain).Put("/access/users/{username}", h.putUserGrant)
			r.With(maintain).Delete("/access/users/{username}", h.deleteUserGrant)
			r.With(maintain).Put("/access/teams/{team_id}", h.putTeamGrant)
			r.With(maintain).Delete("/access/teams/{team_id}", h.deleteTeamGrant)

			r.With(read).Get("/branches", h.listBranches)
			r.With(read).Get("/tags", h.listTags)
			r.With(read).Get("/tree", h.getTree)
			r.With(read).Get("/blob", h.getBlob)
			r.With(read).Get("/raw", h.getRaw)
			r.With(read).Get("/commits", h.listCommits)
			r.With(read).Get("/commits/{sha}", h.getCommit)

			// Merge requests (WBS-8.2, part 1).
			r.With(read).Get("/compare", h.compare)
			r.With(read).Get("/merge-requests", h.listMergeRequests)
			r.With(write).Post("/merge-requests", h.createMergeRequest)
			r.With(read).Get("/merge-requests/{number}", h.getMergeRequest)
			r.With(write).Patch("/merge-requests/{number}", h.updateMergeRequest)
			r.With(read).Get("/merge-requests/{number}/diff", h.getMergeRequestDiff)
			r.With(write).Post("/merge-requests/{number}/approvals", h.approve)
			r.With(write).Delete("/merge-requests/{number}/approvals", h.unapprove)
			r.With(write).Post("/merge-requests/{number}/merge", h.merge)

			// Pipelines (WBS-10.5). Each route also checks that the pipeline
			// or job in the URL belongs to this repository.
			r.Group(func(r chi.Router) {
				r.Use(h.requireCI)
				r.With(read).Get("/pipelines", h.listPipelines)
				r.With(write).Post("/pipelines", h.runPipeline)
				r.With(read).Get("/pipelines/{id}", h.getPipeline)
				r.With(write).Post("/pipelines/{id}/cancel", h.cancelPipeline)
				r.With(write).Post("/pipelines/{id}/retry", h.retryPipeline)
				r.With(read).Get("/jobs/{id}", h.getJob)
				r.With(write).Post("/jobs/{id}/retry", h.retryJob)
				r.With(read).Get("/jobs/{id}/log", h.streamJobLog)
				r.With(read).Get("/jobs/{id}/artifacts", h.listArtifacts)
				r.With(read).Get("/jobs/{id}/artifacts/{name}", h.downloadArtifact)
			})

			// CI secrets (FR-62): write-only values, for whoever may change
			// the repository's settings.
			r.Group(func(r chi.Router) {
				r.Use(h.requireSecrets, maintain)
				r.Get("/ci/secrets", h.listSecrets)
				r.Put("/ci/secrets/{name}", h.putSecret)
				r.Delete("/ci/secrets/{name}", h.deleteSecret)
			})
		})
	})
}

const (
	defaultPageSize = 50
	maxPageSize     = 100

	// Query limits of the contract. git-svc checks the content of refs and
	// paths; these only stop oversized input before it gets there.
	maxRefLen   = 255
	maxQueryLen = 255
	maxPathLen  = 4096
)

// pageSize reads page_size, or answers 400 and returns false.
func pageSize(w http.ResponseWriter, r *http.Request) (int32, bool) {
	v := r.URL.Query().Get("page_size")
	if v == "" {
		return defaultPageSize, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxPageSize {
		httpx.Error(w, http.StatusBadRequest, "page_size must be between 1 and 100")
		return 0, false
	}
	return int32(n), true
}

// queryParam reads a query parameter of at most max bytes, or answers 400
// and returns false.
func queryParam(w http.ResponseWriter, r *http.Request, name string, max int) (string, bool) {
	v := r.URL.Query().Get(name)
	if len(v) > max {
		httpx.Error(w, http.StatusBadRequest, name+" must be at most "+strconv.Itoa(max)+" bytes")
		return "", false
	}
	return v, true
}

// refAndPath reads the ref and path query parameters shared by the content
// routes. A required path must not be empty.
func refAndPath(w http.ResponseWriter, r *http.Request, pathRequired bool) (ref, path string, ok bool) {
	if ref, ok = queryParam(w, r, "ref", maxRefLen); !ok {
		return "", "", false
	}
	if path, ok = queryParam(w, r, "path", maxPathLen); !ok {
		return "", "", false
	}
	if pathRequired && path == "" {
		httpx.Error(w, http.StatusBadRequest, "path is required")
		return "", "", false
	}
	return ref, path, true
}
