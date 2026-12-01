package app

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/gateway/portal"
	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

// Surfaces mounts the independently versioned product and operator
// contracts. Every route, and every file, is reached only through
// Identity's authentication and the access policy.
type Surfaces struct {
	Product, Operator http.Handler
	// SSO is the browser's way through single sign-on, under /auth/.
	SSO      http.Handler
	Identity idapi.Authenticator
	Log      *slog.Logger
}

// Router assembles module routes, local compatibility routes and portal assets.
func Router(
	site, generated string,
	hosts []string,
	legacy http.Handler,
	surfaces Surfaces,
) http.Handler {
	log := surfaces.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	guard := idhttp.Authenticate(surfaces.Identity, access, log)
	r := chi.NewRouter()
	r.Handle("/api", guard(legacy))
	r.Handle("/api/*", guard(legacy))
	if surfaces.Product != nil {
		r.Handle("/api/v1", guard(surfaces.Product))
		r.Handle("/api/v1/*", guard(surfaces.Product))
	}
	if surfaces.SSO != nil {
		r.Handle("/auth/*", guard(surfaces.SSO))
	}
	if surfaces.Operator != nil {
		r.Handle("/operator/v1", guard(surfaces.Operator))
		r.Handle("/operator/v1/*", guard(surfaces.Operator))
	}
	return portal.Handler(site, generated, hosts, r, portal.Options{FileMiddleware: guard})
}
