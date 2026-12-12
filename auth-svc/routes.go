package authsvc

import (
	"time"

	"github.com/git2-project/git2/internal/ratelimit"
	"github.com/go-chi/chi/v5"
)

// Per-client-IP budgets for the unauthenticated surface. Loose on purpose:
// they stop a single-source hammer, the credential check is the real boundary.
// /refresh is the loosest: clients call it on every cold start.
const (
	registerLimit = 10
	loginLimit    = 20
	logoutLimit   = 30
	refreshLimit  = 60
	setupLimit    = 10
	instanceLimit = 120
	// oidcLimit is per client IP for each of start, callback and exchange.
	// Behind a campus or company NAT many people share one IP, and a
	// sign-in takes one of each; states and codes are single-use 256-bit
	// values, so the limit only guards against load, not guessing.
	oidcLimit = 120
	// LDAP sign-in has the password budget: each try is a bind at the
	// directory, which may lock the account after a few failures.
	ldapLoginLimit = loginLimit
	publicWindow   = time.Minute
)

// Mount registers every /auth/* and /setup/* route on r.
func (h *Handler) Mount(r chi.Router) {
	if h.deps.Setup != nil {
		r.Route("/setup", func(r chi.Router) {
			r.Get("/status", h.SetupStatus)
			r.With(ratelimit.ByIP(h.deps.Redis, "setup-admin", setupLimit, publicWindow)).Post("/admin", h.SetupAdmin)
		})
	}

	r.Route("/auth", func(r chi.Router) {
		rdb := h.deps.Redis
		r.With(ratelimit.ByIP(rdb, "auth-register", registerLimit, publicWindow)).Post("/register", h.Register)
		r.With(ratelimit.ByIP(rdb, "auth-login", loginLimit, publicWindow)).Post("/login", h.Login)
		r.With(ratelimit.ByIP(rdb, "auth-refresh", refreshLimit, publicWindow)).Post("/refresh", h.Refresh)
		// Logout works with or without a valid token, so it stays public.
		r.With(ratelimit.ByIP(rdb, "auth-logout", logoutLimit, publicWindow)).Post("/logout", h.Logout)

		if h.deps.PATs != nil {
			// The CLI checks its token with /me (FR-83), so /me takes PATs.
			// Managing tokens takes a session: a leaked token cannot make more.
			r.With(RequireAuth(h.deps.JWT, rdb, AcceptPATs(h.deps.PATs))).Get("/me", h.Me)
			r.Route("/tokens", func(r chi.Router) {
				r.Use(RequireAuth(h.deps.JWT, rdb))
				r.Get("/", h.ListPATs)
				r.Post("/", h.CreatePAT)
				r.Delete("/{token_id}", h.DeletePAT)
			})
		} else {
			r.With(RequireAuth(h.deps.JWT, rdb)).Get("/me", h.Me)
		}
		if h.deps.SSHKeys != nil {
			// Like tokens, keys are managed with a session only.
			r.Route("/ssh-keys", func(r chi.Router) {
				r.Use(RequireAuth(h.deps.JWT, rdb))
				r.Get("/", h.ListSSHKeys)
				r.Post("/", h.AddSSHKey)
				r.Delete("/{key_id}", h.DeleteSSHKey)
			})
		}

		// The instance's name, for the sign-in pages: public, like the
		// sign-in routes, and read on every sign-in page load.
		r.With(ratelimit.ByIP(rdb, "auth-instance", instanceLimit, publicWindow)).Get("/instance", h.Instance)

		r.With(ratelimit.ByIP(rdb, "oidc-providers", oidcLimit, publicWindow)).Get("/oidc/providers", h.OIDCProviders)
		r.With(ratelimit.ByIP(rdb, "oidc-start", oidcLimit, publicWindow)).Get("/oidc/{slug}/start", h.OIDCStart)
		r.With(ratelimit.ByIP(rdb, "oidc-callback", oidcLimit, publicWindow)).Get("/oidc/{slug}/callback", h.OIDCCallback)
		r.With(ratelimit.ByIP(rdb, "oidc-exchange", oidcLimit, publicWindow)).Post("/oidc/exchange", h.OIDCExchange)

		r.Get("/ldap", h.LDAPStatus)
		r.With(ratelimit.ByIP(rdb, "ldap-login", ldapLoginLimit, publicWindow)).Post("/ldap/login", h.LDAPLogin)
	})
}
