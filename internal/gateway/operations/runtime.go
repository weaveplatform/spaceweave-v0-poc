// Package operations exposes installation diagnostics and administration
// (the brand, and the organisation's sites, buildings and floors) through
// the operator API.
package operations

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
	"github.com/weaveplatform/spaceweave/internal/platform/resources"
	"github.com/weaveplatform/spaceweave/internal/platform/telemetry"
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
	// Dashboard provides contextual reads and the caller's personal view.
	Dashboard dashapi.Dashboard
	// RateLimit limits each operation, once routed, by its cost class;
	// nil is no limit.
	RateLimit func(http.Handler) http.Handler
	// Resources hands out live readings of the server's memory and CPU; the
	// readings stream answers 404 without it.
	Resources interface {
		Subscribe() (<-chan resources.Reading, func())
	}
	// Done closes when the server is stopping, so that open streams end
	// before the HTTP server waits for them; nil is never.
	Done <-chan struct{}
	// StreamLimit is how long one stream stays open; 0 is
	// resources.StreamLimit.
	StreamLimit time.Duration

	streamsMu sync.Mutex
	// streams counts each caller's open streams; it is made on first use.
	streams map[string]int
}

var _ operator.StrictServerInterface = (*Server)(nil)

// Handler serves the operator API. Who may call each route is decided
// before it, by the identity middleware the application mounts it behind.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.Route)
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

// maxStreams is how many streams one caller may hold open at once (owner
// decision 6); the 429 detail in tooManyStreams says the same number.
const maxStreams = 2

// StreamRuntimeResources streams a reading every second to an operator. The
// caller's slot is taken here and given back when the stream's Visit
// returns: the strict wrapper always calls Visit when this returns no error.
func (s *Server) StreamRuntimeResources(
	ctx context.Context,
	_ operator.StreamRuntimeResourcesRequestObject,
) (operator.StreamRuntimeResourcesResponseObject, error) {
	if s.Resources == nil {
		return nil, &httpkit.Error{
			Status: http.StatusNotFound,
			Slug:   "not-found",
			Detail: "Runtime readings are not served here.",
		}
	}
	key := streamCaller(ctx)
	s.streamsMu.Lock()
	defer s.streamsMu.Unlock()
	if s.streams[key] >= maxStreams {
		return tooManyStreams{}, nil
	}
	if s.streams == nil {
		s.streams = map[string]int{}
	}
	s.streams[key]++
	return resourceStream{ctx: ctx, s: s, key: key}, nil
}

// streamCaller keys a caller as the rate limiter does. Only the context is
// at hand here, not the request, so the limiter's last resort of the remote
// address becomes "ip:unknown"; behind the access guard a stream always has
// a signed-in principal, so neither fallback is reached in practice.
func streamCaller(ctx context.Context) string {
	if p, ok := kernel.PrincipalFrom(ctx); ok && p.Kind != kernel.KindAnonymous {
		return p.Actor()
	}
	if ip := kernel.RequestFrom(ctx).SourceIP; ip != "" {
		return "ip:" + ip
	}
	return "ip:unknown"
}

func (s *Server) releaseStream(key string) {
	s.streamsMu.Lock()
	defer s.streamsMu.Unlock()
	if s.streams[key]--; s.streams[key] <= 0 {
		delete(s.streams, key)
	}
}

type tooManyStreams struct{}

func (tooManyStreams) VisitStreamRuntimeResourcesResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", "5")
	httpkit.WriteProblem(w, http.StatusTooManyRequests, "too-many-streams",
		"This caller already has 2 open streams. Close one and try again.")
	return nil
}

// resourceStream is one open stream. Its Visit runs for the stream's whole
// life and holds one of its caller's slots until it returns.
type resourceStream struct {
	// ctx is the request's, kept because the strict wrapper passes Visit no
	// context; it is done when the client goes.
	ctx context.Context
	s   *Server
	key string
}

func (st resourceStream) VisitStreamRuntimeResourcesResponse(w http.ResponseWriter) error {
	readings, unsubscribe := st.s.Resources.Subscribe()
	// The slot is given back before unsubscribing, which can wait for the
	// sampler to stop: by the time this caller's readings stop, its slot is
	// free again.
	defer func() {
		st.s.releaseStream(st.key)
		unsubscribe()
	}()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	// A buffering proxy would hold readings back until the stream ends.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	// A failed write or flush means the client has gone, the usual way a
	// stream ends, so it ends this one without an error.
	send := func(event string) bool {
		if _, err := io.WriteString(w, event); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 3000\n\n") {
		return nil
	}

	limit := st.s.StreamLimit
	if limit == 0 {
		limit = resources.StreamLimit
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		select {
		case r, ok := <-readings:
			if !ok {
				return nil
			}
			// RuntimeReading holds only numbers and a time, so marshalling
			// it cannot fail.
			data, _ := json.Marshal(runtimeReading(r))
			if !send("event: reading\nid: " + strconv.FormatInt(r.At.UnixMilli(), 10) +
				"\ndata: " + string(data) + "\n\n") {
				return nil
			}
		case <-timer.C:
			send("event: end\ndata: {\"reason\":\"time-limit\"}\n\n")
			return nil
		case <-st.s.Done:
			send("event: end\ndata: {\"reason\":\"shutdown\"}\n\n")
			return nil
		case <-st.ctx.Done():
			return nil
		}
	}
}

// runtimeReading is r as the contract's RuntimeReading. A figure the host
// does not report stays nil, so it is sent as null, and a server outside a
// container sends no container at all.
func runtimeReading(r resources.Reading) operator.RuntimeReading {
	var out operator.RuntimeReading
	out.At = r.At.UTC()
	out.Memory.InUse = r.InUse
	out.Memory.FromSystem = r.FromSystem
	out.Memory.ForData = r.ForData
	if c := r.Container; c != nil {
		out.Container = &struct {
			MemoryLimit *int64 `json:"memoryLimit"`
			MemoryUsed  int64  `json:"memoryUsed"`
		}{MemoryLimit: c.Limit, MemoryUsed: c.Used}
	}
	out.Cleanup.Runs = r.CleanupRuns
	out.Cleanup.LastPauseMs = float32(r.LastPause.Seconds() * 1000)
	if r.CPUPercent != nil {
		percent := float32(*r.CPUPercent)
		out.Cpu.Percent = &percent
	}
	out.Cpu.Cores = r.Cores
	out.Tasks = r.Tasks
	return out
}
