// Package config loads process configuration from the environment. A .env at
// the repo root (or one level up, when run from a subdirectory) is read first;
// real environment variables always win over it.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/git2-project/git2/internal/realip"
	"github.com/joho/godotenv"
)

type Config struct {
	ServerPort  string
	Environment string // "dev" | "prod"

	// PostgresDSN points at the Supabase project (dev) or the production
	// Postgres. Supabase's transaction pooler (port 6543) is detected and
	// handled in internal/database.
	PostgresDSN      string
	PostgresMaxConns int32

	RedisAddr     string
	RedisPassword string

	JWTSecret          string
	AccessTokenExpiry  time.Duration
	RefreshTokenExpiry time.Duration

	// SetupToken (GIT2_SETUP_TOKEN) fixes the one-time first-admin setup
	// token for scripted installs. Empty: auth-svc generates one and logs it.
	// Its length is checked by authsvc.PrepareSetup.
	SetupToken string
	// TrustedProxies are the addresses whose X-Real-IP is believed: the
	// gateway (TRUSTED_PROXY_CIDRS). Empty means none.
	TrustedProxies []netip.Prefix

	// SecretKey (GIT2_SECRET_KEY) encrypts the secrets kept in the database,
	// such as OIDC client secrets and the LDAP bind password
	// (internal/secretbox). Empty: OIDC and LDAP are off.
	SecretKey string
	// GitSvcGRPCAddr is git-svc's gRPC address (GIT_SVC_GRPC_ADDR), the same
	// variable the gateway reads.
	GitSvcGRPCAddr string
	// GitSvcHealthURL is git-svc's /healthz on its Smart HTTP port: the
	// gateway's GIT_SVC_HTTP_URL plus /healthz. The health dashboard reads it.
	GitSvcHealthURL string
	// CISvcHealthURL (CI_SVC_HEALTH_URL) is ci-svc's /healthz on its metrics
	// port, such as http://ci-svc:9092/healthz (git2#93). Empty: the health
	// dashboard lists ci-svc as not configured.
	CISvcHealthURL string
	// ExternalURL (GIT2_EXTERNAL_URL) is the address users type,
	// scheme://host[:port] without a trailing slash; dash-api builds clone
	// URLs from it. Required in prod; in dev it defaults to the gateway on
	// localhost.
	ExternalURL string
}

// devExternalURL is the gateway's default dev address (GATEWAY_PORT=8000).
const devExternalURL = "http://localhost:8000"

func Load() (*Config, error) {
	_ = godotenv.Load(".env", "../.env")

	cfg := &Config{
		ServerPort:    getenv("SERVER_PORT", "8080"),
		Environment:   getenv("ENVIRONMENT", "dev"),
		PostgresDSN:   os.Getenv("POSTGRES_DSN"),
		RedisAddr:     getenv("REDIS_ADDR", "localhost:6379"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		SetupToken:    os.Getenv("GIT2_SETUP_TOKEN"),
		SecretKey:     os.Getenv("GIT2_SECRET_KEY"),

		GitSvcGRPCAddr: getenv("GIT_SVC_GRPC_ADDR", "localhost:9090"),
	}

	maxConns, err := strconv.Atoi(getenv("POSTGRES_MAX_CONNS", "10"))
	if err != nil {
		return nil, fmt.Errorf("POSTGRES_MAX_CONNS: %w", err)
	}
	cfg.PostgresMaxConns = int32(maxConns)

	if cfg.AccessTokenExpiry, err = time.ParseDuration(getenv("JWT_EXPIRY", "15m")); err != nil {
		return nil, fmt.Errorf("JWT_EXPIRY: %w", err)
	}
	if cfg.RefreshTokenExpiry, err = time.ParseDuration(getenv("REFRESH_TOKEN_EXPIRY", "720h")); err != nil {
		return nil, fmt.Errorf("REFRESH_TOKEN_EXPIRY: %w", err)
	}

	if cfg.TrustedProxies, err = realip.ParsePrefixes(os.Getenv("TRUSTED_PROXY_CIDRS")); err != nil {
		return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS: %w", err)
	}

	gitHTTP, err := serviceURL(getenv("GIT_SVC_HTTP_URL", "http://localhost:9080"))
	if err != nil {
		return nil, fmt.Errorf("GIT_SVC_HTTP_URL: %w", err)
	}
	cfg.GitSvcHealthURL = strings.TrimSuffix(gitHTTP, "/") + "/healthz"
	if v := os.Getenv("CI_SVC_HEALTH_URL"); v != "" {
		if cfg.CISvcHealthURL, err = serviceURL(v); err != nil {
			return nil, fmt.Errorf("CI_SVC_HEALTH_URL: %w", err)
		}
	}

	if cfg.ExternalURL, err = externalURL(os.Getenv("GIT2_EXTERNAL_URL"), cfg.Environment); err != nil {
		return nil, fmt.Errorf("GIT2_EXTERNAL_URL: %w", err)
	}

	if maxConns < 1 || maxConns > 1000 {
		return nil, fmt.Errorf("POSTGRES_MAX_CONNS must be between 1 and 1000")
	}
	if cfg.AccessTokenExpiry <= 0 || cfg.RefreshTokenExpiry <= 0 {
		return nil, fmt.Errorf("JWT_EXPIRY and REFRESH_TOKEN_EXPIRY must be positive")
	}
	if cfg.PostgresDSN == "" {
		return nil, fmt.Errorf("POSTGRES_DSN is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}
	return cfg, nil
}

// externalURL checks GIT2_EXTERNAL_URL: http or https, a host, nothing after
// it. Empty is allowed outside prod and means devExternalURL.
func externalURL(raw, env string) (string, error) {
	if raw == "" {
		if env == "prod" {
			return "", fmt.Errorf("required in prod")
		}
		return devExternalURL, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("must be http(s)://<host>[:port], got %q", raw)
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

// serviceURL checks the address of another service on the instance
// network: http or https and a host, no credentials, query or fragment.
func serviceURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("must be http(s)://<host>[:port][/path], without credentials, query or fragment")
	}
	return u.String(), nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
