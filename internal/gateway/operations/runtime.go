// Package operations exposes installation diagnostics and administration
// (the brand, and the organisation's sites, buildings and floors) through
// the operator API.
package operations

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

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
	// Access is the relationships administrators read and change; those
	// routes answer 404 without it.
	Access idapi.AccessAdmin
	// Authorizer decides each place change on the place itself, and is
	// told when the places move; without it the route's gate is the only
	// check.
	Authorizer idapi.Authorizer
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
	return operator.HandlerWithOptions(
		strict,
		operator.ChiServerOptions{
			BaseURL:          "/operator/v1",
			BaseRouter:       r,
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
