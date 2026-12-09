package telemetry

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"
)

// HTTP measures API requests, including those refused by the access guard.
func (t *Telemetry) HTTP() func(http.Handler) http.Handler {
	if !t.Enabled() {
		return func(h http.Handler) http.Handler { return h }
	}
	instrument := otelhttp.NewMiddleware("",
		otelhttp.WithTracerProvider(t.TracerProvider()),
		otelhttp.WithMeterProvider(t.MeterProvider()),
		otelhttp.WithPropagators(propagation.TraceContext{}),
		otelhttp.WithRouteTracking(),
	)
	return func(next http.Handler) http.Handler {
		h := instrument(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The guard can answer before the surface router runs. Give otelhttp
			// the API mount without the preceding portal pattern.
			setLastRoute(r)
			h.ServeHTTP(w, r)
		})
	}
}

// Route captures the surface router's matched template for the enclosing HTTP middleware.
func Route(next http.Handler) http.Handler {
	return otelhttp.RouteMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		// chi joins the mount /api/v1/* and the full inner pattern
		// /api/v1/floorplans/{id}, doubling the prefix. Each is already absolute.
		setLastRoute(r)
	}))
}

func setLastRoute(r *http.Request) {
	if rc := chi.RouteContext(r.Context()); rc != nil && len(rc.RoutePatterns) > 0 {
		r.Pattern = rc.RoutePatterns[len(rc.RoutePatterns)-1]
	}
}
