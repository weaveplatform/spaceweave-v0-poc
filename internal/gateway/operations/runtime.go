// Package operations exposes installation diagnostics and administration
// (the brand, and the organisation's sites, buildings and floors) through
// the operator API.
package operations

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// Plans is the read-only query authority required by installation diagnostics.
type Plans interface{ List() ([]api.Entry, error) }

// Server reads platform state without acquiring business mutation authority.
type Server struct {
	Plans           Plans
	Version, Tracer string
	Workers         int
	// Storage is the blob store, as start-up found it.
	Storage operator.Storage
	// Branding is the brand operators may change; the branding routes
	// answer 404 without it.
	Branding Brand
	// Workplace is the organisation and its places; the place routes
	// answer 404 without it.
	Workplace Workplace
	// Identity is people, roles, tokens and sign-in settings; those routes
	// answer 404 without it.
	Identity idapi.Admin
	// Access is policy administration; its routes answer 404 without it.
	Access idapi.IAM
	// Events is the audit log and event subscriptions; their routes
	// answer 404 without it.
	Events evapi.Service
	// RateLimit limits each operation, once routed, by its cost class;
	// nil is no limit.
	RateLimit func(http.Handler) http.Handler
}

var _ operator.StrictServerInterface = (*Server)(nil)

// Handler serves the operator API. Who may call each route is decided
// before it, by the identity middleware the application mounts it behind.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(strictJSON)
	strict := operator.NewStrictHandlerWithOptions(
		s,
		nil,
		operator.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  httpkit.RequestError,
			ResponseErrorHandlerFunc: httpkit.ResponseError,
		},
	)
	var middlewares []operator.MiddlewareFunc
	if s.RateLimit != nil {
		middlewares = append(middlewares, s.RateLimit)
	}
	return operator.HandlerWithOptions(
		strict,
		operator.ChiServerOptions{
			BaseURL:          "/operator/v1",
			BaseRouter:       r,
			Middlewares:      middlewares,
			ErrorHandlerFunc: httpkit.RequestError,
		},
	)
}

// GetRuntime reports configured concurrency, the blob store and actual
// catalogue state counts.
func (s *Server) GetRuntime(
	_ context.Context,
	_ operator.GetRuntimeRequestObject,
) (operator.GetRuntimeResponseObject, error) {
	entries, err := s.Plans.List()
	if err != nil {
		return nil, &httpkit.Error{
			Status: http.StatusServiceUnavailable,
			Slug:   "runtime-unavailable",
			Detail: "Processing state is temporarily unavailable.",
		}
	}
	var out operator.Runtime
	out.Version, out.Tracer, out.Workers, out.Storage = s.Version, s.Tracer, s.Workers, s.Storage
	for _, entry := range entries {
		switch entry.Status {
		case api.Queued:
			out.Queue.Queued++
		case api.Converting:
			out.Queue.Converting++
		case api.Tracing:
			out.Queue.Tracing++
		case api.Draft:
			out.Queue.Draft++
		case api.Approved:
			out.Queue.Approved++
		case api.Failed:
			out.Queue.Failed++
		}
	}
	return operator.GetRuntime200JSONResponse(out), nil
}

// StreamRuntimeResources answers 501 until LIVE-04 (#126) replaces it with
// the stream; it exists now so the contract and the server can be generated
// and built ahead of the sampler that feeds it.
func (s *Server) StreamRuntimeResources(
	_ context.Context,
	_ operator.StreamRuntimeResourcesRequestObject,
) (operator.StreamRuntimeResourcesResponseObject, error) {
	return nil, &httpkit.Error{
		Status: http.StatusNotImplemented,
		Slug:   "not-implemented",
		Detail: "Streaming readings is not available yet.",
	}
}
