package app

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/gateway/portal"
	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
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
	// Telemetry wraps the product and operator APIs outside authentication so
	// refused requests are measured too. A nil middleware instruments nothing.
	Telemetry func(http.Handler) http.Handler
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
	instrument := surfaces.Telemetry
	if instrument == nil {
		instrument = func(h http.Handler) http.Handler { return h }
	}
	guard := idhttp.Authenticate(surfaces.Identity, access, log)
	r := chi.NewRouter()
	r.Use(requests)
	r.Handle("/api", guard(legacy))
	r.Handle("/api/*", guard(legacy))
	if surfaces.Product != nil {
		r.Handle("/api/v1", instrument(guard(surfaces.Product)))
		r.Handle("/api/v1/*", instrument(guard(surfaces.Product)))
	}
	if surfaces.SSO != nil {
		r.Handle("/auth/*", guard(surfaces.SSO))
	}
	if surfaces.Operator != nil {
		operator := instrument(dashboardCache(guard(surfaces.Operator)))
		r.Handle("/operator/v1", operator)
		r.Handle("/operator/v1/*", operator)
	}
	return portal.Handler(site, generated, hosts, r, portal.Options{FileMiddleware: guard})
}

func dashboardCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const dashboard = "/operator/v1/dashboard"
		clean := path.Clean("/" + r.URL.Path)
		if clean == dashboard || strings.HasPrefix(clean, dashboard+"/") {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// RequestIDHeader carries a request's id, given or made, back to the
// caller; the events the request causes carry it too, so it is how a
// change is found in the audit log.
const RequestIDHeader = "X-Request-Id"

// requestID is an id a caller may choose: short and plain, so it can't
// forge another field of an event or a log line.
var requestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// requests gives each request an id, keeping a well-formed one the caller
// sent, and notes where it came from. The address is the connection's:
// a forwarding header could be anyone's word, and nothing here says which
// proxy to believe.
func requests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if !requestID.MatchString(id) {
			b := make([]byte, 12)
			_, _ = rand.Read(b)
			id = "req_" + hex.EncodeToString(b)
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(kernel.WithRequest(r.Context(), kernel.Request{ID: id, SourceIP: ip})))
	})
}
