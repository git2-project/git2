// Command git2 is the single binary that runs git2's control-plane services.
// Today that is auth-svc, admin-api and dash-api; the other services mount on
// the same router as they land.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	gitv1 "github.com/git2-project/git2-codeplane/gen/go/git/v1"
	civ1 "github.com/git2-project/git2-runner/app/gen/go/ci/v1"
	adminapi "github.com/git2-project/git2/admin-api"
	authsvc "github.com/git2-project/git2/auth-svc"
	dashapi "github.com/git2-project/git2/dash-api"
	"github.com/git2-project/git2/internal/cache"
	"github.com/git2-project/git2/internal/config"
	"github.com/git2-project/git2/internal/database"
	"github.com/git2-project/git2/internal/httpx"
	authjwt "github.com/git2-project/git2/internal/jwt"
	"github.com/git2-project/git2/internal/realip"
	"github.com/git2-project/git2/internal/secretbox"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	portFlag := flag.String("port", "", "override SERVER_PORT env")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	if *portFlag != "" {
		cfg.ServerPort = *portFlag
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := run(ctx, cfg); err != nil {
		slog.Error("git2 stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg *config.Config) error {
	db, err := database.NewPostgresPool(ctx, cfg.PostgresDSN, cfg.PostgresMaxConns)
	if err != nil {
		return err
	}
	defer db.Close()

	rdb, err := cache.NewRedisClient(ctx, cfg.RedisAddr, cfg.RedisPassword)
	if err != nil {
		return err
	}
	defer rdb.Close()

	store := authsvc.NewPostgresStore(db)
	setup, err := authsvc.PrepareSetup(ctx, store, cfg.SetupToken)
	if err != nil {
		return err
	}
	switch {
	case setup.Done:
	case setup.Token != "":
		// Printed once: only its hash is stored.
		slog.Warn("no admin yet: create the first one with POST /api/setup/admin and this one-time setup token",
			"setup_token", setup.Token, "expires_at", setup.ExpiresAt)
	case setup.Kept:
		slog.Warn("no admin yet: the setup token printed by an earlier start is still valid; restart after it expires for a new one",
			"expires_at", setup.ExpiresAt)
	default:
		slog.Info("no admin yet: setup token taken from GIT2_SETUP_TOKEN", "expires_at", setup.ExpiresAt)
	}

	// config.Load has already checked GIT2_EXTERNAL_URL, so this parse cannot fail.
	externalURL, err := url.Parse(cfg.ExternalURL)
	if err != nil {
		return err
	}
	oidcSettings := authsvc.OIDCSettings{ExternalURL: externalURL}
	if cfg.SecretKey != "" {
		// A key that is set but unusable is a mistake to fix, not a reason
		// to run with OIDC silently off.
		if oidcSettings.Box, err = secretbox.New(cfg.SecretKey); err != nil {
			return fmt.Errorf("GIT2_SECRET_KEY: %w", err)
		}
	}
	if !oidcSettings.On() {
		slog.Info("OIDC single sign-on is off: set GIT2_SECRET_KEY to turn it on")
	}
	// LDAP uses the same key, for the service account's password.
	// Plain ldap:// to another host only outside prod: a dev directory in
	// another container (docs/design/ldap-v0.md).
	ldapDir := authsvc.LDAPDirectory{Box: oidcSettings.Box, AllowPlaintext: cfg.Environment != "prod"}
	if !ldapDir.On() {
		slog.Info("LDAP sign-in is off: set GIT2_SECRET_KEY to turn it on")
	}
	jwtMgr := authjwt.NewManager(cfg.JWTSecret, cfg.AccessTokenExpiry, cfg.RefreshTokenExpiry)
	auth, err := authsvc.NewHandler(authsvc.Deps{
		Users:     store,
		Setup:     store,
		Providers: store,
		OIDC:      oidcSettings,
		PATs:      store,
		SSHKeys:   store,
		LDAPStore: store,
		LDAP:      ldapDir,
		JWT:       jwtMgr,
		Redis:     rdb,
	})
	if err != nil {
		return err
	}
	admin := adminapi.NewHandler(adminapi.Deps{
		Users: store, Teams: store, OIDCProviders: store, OIDC: oidcSettings,
		LDAPStore: store, LDAP: ldapDir,
		JWT: jwtMgr, Redis: rdb,
	})

	// git-svc's gRPC port is reachable only on the instance's internal
	// network, so plain gRPC, as in the gateway. NewClient dials on first use:
	// git2 starts while git-svc is down, and Dash answers 503 until it is up.
	gitConn, err := grpc.NewClient(cfg.GitSvcGRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("git-svc client: %w", err)
	}
	defer gitConn.Close()
	// ci-svc is optional: without CI_SVC_GRPC_ADDR the instance has no CI and
	// dash-api's pipeline routes say so. Its internal port is on the instance
	// network too, and ci-svc checks no permissions: dash-api does.
	var pipelines civ1.PipelineServiceClient
	if cfg.CiSvcGRPCAddr != "" {
		ciConn, err := grpc.NewClient(cfg.CiSvcGRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return fmt.Errorf("ci-svc client: %w", err)
		}
		defer ciConn.Close()
		pipelines = civ1.NewPipelineServiceClient(ciConn)
	}
	// Repository access lives in dash-api's own schema, dash_api; teams come
	// from auth-svc (docs/design/repo-access-v0.md).
	dashStore := dashapi.NewPostgresStore(db)
	dash, err := dashapi.NewHandler(dashapi.Deps{
		Users:         store,
		Teams:         store,
		Store:         dashStore,
		MergeRequests: dashStore,
		Access:        dashapi.NewAccess(dashStore, store),
		Repos:         gitv1.NewRepositoryServiceClient(gitConn),
		Refs:          gitv1.NewRefServiceClient(gitConn),
		Commits:       gitv1.NewCommitServiceClient(gitConn),
		Diffs:         gitv1.NewDiffServiceClient(gitConn),
		Operations:    gitv1.NewOperationServiceClient(gitConn),
		Pipelines:     pipelines,
		JWT:           jwtMgr,
		Redis:         rdb,
		PATs:          store,
		ExternalURL:   cfg.ExternalURL,
	})
	if err != nil {
		return err
	}

	r := chi.NewRouter()
	// realip first, so the logger and the rate limits see the client, not the gateway.
	r.Use(realip.FromTrusted(cfg.TrustedProxies), middleware.RequestID, middleware.Logger, middleware.Recoverer, middleware.Timeout(30*time.Second))
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Route("/api", func(r chi.Router) {
		auth.Mount(r)
		admin.Mount(r)
		dash.Mount(r)
	})

	srv := &http.Server{
		Addr:              ":" + cfg.ServerPort,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      35 * time.Second, // past middleware.Timeout's 30s
		IdleTimeout:       2 * time.Minute,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("git2 listening", "port", cfg.ServerPort, "env", cfg.Environment)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
