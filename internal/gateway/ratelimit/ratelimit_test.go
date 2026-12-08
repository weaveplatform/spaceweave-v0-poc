package ratelimit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time                 { return c.t }
func (c *clock) advance(d time.Duration)        { c.t = c.t.Add(d) }
func newClock() *clock                          { return &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }
func ok(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

func router(l *Limiter) http.Handler {
	r := chi.NewRouter()
	r.With(l.Middleware).Post("/api/v1/floorplans", ok)
	r.With(l.Middleware).Get("/api/v1/floorplans", ok)
	r.With(l.Middleware).Get("/api/v1/unlisted", ok)
	return r
}

func call(t *testing.T, h http.Handler, method, path string, p *kernel.Principal, ip string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	ctx := req.Context()
	if p != nil {
		ctx = kernel.WithPrincipal(ctx, *p)
	}
	if ip != "" {
		ctx = kernel.WithRequest(ctx, kernel.Request{SourceIP: ip})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req.WithContext(ctx))
	return w
}

func TestUnitExpensiveBucketRunsOutAndRefills(t *testing.T) {
	c := newClock()
	h := router(New(Limits{Standard: Rate{100, time.Minute}, Expensive: Rate{2, time.Minute}}, c.now))
	ada := &kernel.Principal{ID: "u1", Kind: kernel.KindUser}
	for range 2 {
		if w := call(t, h, http.MethodPost, "/api/v1/floorplans", ada, ""); w.Code != http.StatusNoContent {
			t.Fatalf("within the limit: %d", w.Code)
		}
	}
	w := call(t, h, http.MethodPost, "/api/v1/floorplans", ada, "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", w.Code)
	}
	var problem struct {
		Type   string
		Status int
	}
	if err := json.NewDecoder(w.Body).Decode(&problem); err != nil || problem.Status != 429 ||
		problem.Type != "urn:spaceweave:problem:rate-limited" ||
		w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("problem %+v %v", problem, err)
	}
	if got := w.Header().Get("Retry-After"); got != "30" {
		t.Fatalf("Retry-After %q", got)
	}
	if got := w.Header().Get("RateLimit-Policy"); got != `"expensive";q=2;w=60` {
		t.Fatalf("RateLimit-Policy %q", got)
	}
	if got := w.Header().Get("RateLimit"); got != `"expensive";r=0;t=30` {
		t.Fatalf("RateLimit %q", got)
	}
	// Standard operations draw on their own bucket.
	if w := call(t, h, http.MethodGet, "/api/v1/floorplans", ada, ""); w.Code != http.StatusNoContent {
		t.Fatalf("standard: %d", w.Code)
	}
	// So does someone else.
	bob := &kernel.Principal{ID: "app1", Kind: kernel.KindApplication}
	if w := call(t, h, http.MethodPost, "/api/v1/floorplans", bob, ""); w.Code != http.StatusNoContent {
		t.Fatalf("another caller: %d", w.Code)
	}
	c.advance(29 * time.Second)
	if w := call(t, h, http.MethodPost, "/api/v1/floorplans", ada, ""); w.Code != http.StatusTooManyRequests ||
		w.Header().Get("Retry-After") != "1" {
		t.Fatalf("not yet refilled: %d %s", w.Code, w.Header().Get("Retry-After"))
	}
	c.advance(time.Second)
	if w := call(t, h, http.MethodPost, "/api/v1/floorplans", ada, ""); w.Code != http.StatusNoContent {
		t.Fatalf("refilled: %d", w.Code)
	}
}

func TestUnitAnonymousCallersAreLimitedByAddress(t *testing.T) {
	c := newClock()
	h := router(New(Limits{Standard: Rate{1, time.Minute}, Expensive: Rate{1, time.Minute}}, c.now))
	anon := &kernel.Principal{Kind: kernel.KindAnonymous}
	if w := call(t, h, http.MethodGet, "/api/v1/unlisted", anon, "192.0.2.1"); w.Code != http.StatusNoContent {
		t.Fatalf("first: %d", w.Code)
	}
	w := call(t, h, http.MethodGet, "/api/v1/unlisted", anon, "192.0.2.1")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("RateLimit-Policy") != `"standard";q=1;w=60` {
		t.Fatalf("an unlisted route is standard: %d %v", w.Code, w.Header())
	}
	if w := call(t, h, http.MethodGet, "/api/v1/unlisted", anon, "192.0.2.2"); w.Code != http.StatusNoContent {
		t.Fatalf("another address: %d", w.Code)
	}
	// Without the edge's record, the connection's own address.
	if w := call(t, h, http.MethodGet, "/api/v1/unlisted", nil, ""); w.Code != http.StatusNoContent {
		t.Fatalf("remote address: %d", w.Code)
	}
	if w := call(t, h, http.MethodGet, "/api/v1/unlisted", nil, ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("remote address again: %d", w.Code)
	}
}

func TestUnitNoRequestsIsNoLimit(t *testing.T) {
	c := newClock()
	l := New(Limits{Standard: Rate{0, 0}, Expensive: Rate{1, time.Minute}}, c.now)
	h := router(l)
	for range 5 {
		if w := call(t, h, http.MethodGet, "/api/v1/floorplans", nil, "192.0.2.1"); w.Code != http.StatusNoContent {
			t.Fatalf("unlimited: %d", w.Code)
		}
	}
	// Outside a chi route there is no pattern to look up: standard.
	w := httptest.NewRecorder()
	l.Middleware(http.HandlerFunc(ok)).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/floorplans", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unrouted: %d", w.Code)
	}
}

func TestUnitIdleBucketsAreForgotten(t *testing.T) {
	c := newClock()
	l := New(Limits{Standard: Rate{10, time.Minute}, Expensive: Rate{1, 2 * time.Minute}}, c.now)
	h := router(l)
	call(t, h, http.MethodGet, "/api/v1/floorplans", nil, "192.0.2.1")
	call(t, h, http.MethodPost, "/api/v1/floorplans", nil, "192.0.2.1")
	c.advance(118 * time.Second)
	call(t, h, http.MethodGet, "/api/v1/floorplans", nil, "192.0.2.2")
	if len(l.buckets) != 3 {
		t.Fatalf("swept before the longest window: %d", len(l.buckets))
	}
	c.advance(3 * time.Second)
	call(t, h, http.MethodGet, "/api/v1/floorplans", nil, "192.0.2.3")
	// .1's buckets have refilled, after six seconds and two minutes; .2's
	// spent its token three seconds ago and has three to go.
	if len(l.buckets) != 2 {
		t.Fatalf("buckets after a sweep: %d", len(l.buckets))
	}
}

func TestUnitParseRate(t *testing.T) {
	r, err := ParseRate(" 600/1m ")
	if err != nil || r != (Rate{600, time.Minute}) || r.String() != "600/1m0s" {
		t.Fatalf("%v %v", r, err)
	}
	if r, err := ParseRate("0/1s"); err != nil || r.Requests != 0 {
		t.Fatalf("no limit: %v %v", r, err)
	}
	for _, bad := range []string{"600", "x/1m", "600/soon", "-1/1m", "10/1ms"} {
		if _, err := ParseRate(bad); !errors.Is(err, ErrRate) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := Default.Check(); err != nil {
		t.Fatal(err)
	}
	if err := (Limits{Standard: Rate{-1, 0}}).Check(); !errors.Is(err, ErrRate) {
		t.Fatal(err)
	}
	if err := (Limits{Expensive: Rate{1, 0}}).Check(); !errors.Is(err, ErrRate) {
		t.Fatal(err)
	}
}
