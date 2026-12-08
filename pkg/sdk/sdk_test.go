package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

func clientFor(t *testing.T, router http.Handler, options ...Option) *Client {
	t.Helper()
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	c, err := New(server.URL, options...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func jsonReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// paused replaces c's pauses between attempts with a record of them.
func paused(c *Client) *[]time.Duration {
	var pauses []time.Duration
	c.random = func() float64 { return 0 }
	c.sleep = func(ctx context.Context, d time.Duration) error {
		pauses = append(pauses, d)
		return ctx.Err()
	}
	return &pauses
}

type rotating struct{ n atomic.Int32 }

func (r *rotating) Token(context.Context) (string, error) {
	return fmt.Sprintf("swp_%d", r.n.Add(1)), nil
}

func TestUnitGeneratedCallsAreAuthenticatedAndMarked(t *testing.T) {
	router := chi.NewRouter()
	var seen []string
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get(RequestHeader))
			next.ServeHTTP(w, r)
		})
	})
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, map[string]any{"tracer": "auto"})
	})
	router.Get(OperatorPrefix+"/groups", func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, map[string]any{"groups": []any{map[string]any{"id": "g1", "name": "G", "builtIn": false, "version": 1}}})
	})
	router.Post(APIPrefix+"/floorplans/{id}/approve", func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, map[string]any{"plan": map[string]any{"id": "p1"}, "was": "draft"})
	})
	c := clientFor(t, router, WithTokenSource(&rotating{}))
	ctx := t.Context()
	info, err := c.API.GetInfoWithResponse(ctx)
	if err != nil || Check(info.HTTPResponse, info.Body) != nil || info.JSON200 == nil {
		t.Fatalf("info %v %v", info, err)
	}
	groups, err := c.Operator.ListGroupsWithResponse(ctx)
	if err != nil || Check(groups.HTTPResponse, groups.Body) != nil || groups.JSON200.Groups[0].Id != "g1" {
		t.Fatalf("groups %v %v", groups, err)
	}
	approved, err := c.API.ApproveFloorplanWithResponse(ctx, "p1", nil, api.ReviewRequest{})
	if err != nil || Check(approved.HTTPResponse, approved.Body) != nil {
		t.Fatalf("approve %v %v", approved, err)
	}
	want := []string{
		"GET /api/v1/info Bearer swp_1 ",
		"GET /operator/v1/groups Bearer swp_2 ",
		"POST /api/v1/floorplans/p1/approve Bearer swp_3 1",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sent:\n%s", strings.Join(seen, "\n"))
	}
}

type failingSource struct{}

func (failingSource) Token(context.Context) (string, error) { return "", io.ErrUnexpectedEOF }

func TestUnitTokenSourceFailureSendsNothing(t *testing.T) {
	var calls atomic.Int32
	router := chi.NewRouter()
	router.Get(APIPrefix+"/info", func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	c := clientFor(t, router, WithTokenSource(failingSource{}))
	if _, err := c.API.GetInfoWithResponse(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) || calls.Load() != 0 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}
	// An empty token sends no Authorization header at all.
	router.Get(APIPrefix+"/me", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Error("empty token sent")
		}
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	c = clientFor(t, router, WithToken(""))
	if r, err := c.API.GetMeWithResponse(t.Context()); err != nil || Check(r.HTTPResponse, r.Body) != nil {
		t.Fatal(err)
	}
}

func TestUnitCheckReadsProblems(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
		title  string
	}{
		{400, `{"type":"urn:spaceweave:problem:invalid","title":"Bad Request","status":400,"detail":"no name"}`, ErrInvalid, "Bad Request"},
		{422, `{"detail":"too long"}`, ErrInvalid, "Unprocessable Entity"},
		{401, ``, ErrUnauthorized, "Unauthorized"},
		{403, `not json`, ErrForbidden, "Forbidden"},
		{404, `{}`, ErrNotFound, "Not Found"},
		{409, `{"title":"Conflict","instance":"/run/1"}`, ErrConflict, "Conflict"},
		{429, `{}`, ErrRateLimited, "Too Many Requests"},
	} {
		resp := &http.Response{StatusCode: tc.status, Header: http.Header{}}
		err := Check(resp, []byte(tc.body))
		var problem *Problem
		if !errors.As(err, &problem) || !errors.Is(err, tc.want) || problem.Status != tc.status ||
			problem.Title != tc.title || problem.Type == "" || problem.Error() == "" {
			t.Errorf("%d: %+v %v", tc.status, problem, err)
		}
		for _, other := range []error{ErrInvalid, ErrUnauthorized, ErrForbidden, ErrNotFound, ErrConflict, ErrRateLimited, io.EOF} {
			if other != tc.want && errors.Is(err, other) {
				t.Errorf("%d matches %v", tc.status, other)
			}
		}
	}
	err := Check(&http.Response{StatusCode: 400}, []byte(`{"title":"Bad Request","detail":"no name"}`))
	if err.Error() != "Spaceweave HTTP 400: Bad Request: no name" {
		t.Fatal(err)
	}
	if err := Check(&http.Response{StatusCode: 204}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Check(nil, nil); !errors.Is(err, ErrNoResponse) {
		t.Fatal(err)
	}
	limited := &http.Response{StatusCode: 429, Header: http.Header{}}
	limited.Header.Set("Retry-After", "12")
	limited.Header.Set("RateLimit-Policy", `"expensive";q=30;w=60`)
	var problem *Problem
	if !errors.As(Check(limited, nil), &problem) || problem.Bucket != "expensive" || problem.RetryAfter != 12*time.Second {
		t.Fatalf("rate limited: %+v", problem)
	}
	if bucket(`standard;q=600;w=60, "expensive";q=30;w=60`) != "standard" || bucket("") != "" {
		t.Fatal("bucket names")
	}
}

func TestUnitStream(t *testing.T) {
	router := chi.NewRouter()
	router.Get(APIPrefix+"/floorplans/{id}/files/{sha}", func(w http.ResponseWriter, r *http.Request) {
		if chi.URLParam(r, "id") == "gone" {
			jsonReply(w, http.StatusNotFound, map[string]any{"title": "Not Found", "detail": "no such plan"})
			return
		}
		_, _ = io.WriteString(w, "drawing bytes")
	})
	c := clientFor(t, router)
	resp, err := Stream(c.API.DownloadFloorplanFile(t.Context(), "p1", "sha"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "drawing bytes" {
		t.Fatalf("body %q", body)
	}
	if _, err := Stream(c.API.DownloadFloorplanFile(t.Context(), "gone", "sha")); !errors.Is(err, ErrNotFound) { //nolint:bodyclose // Stream closes it
		t.Fatalf("missing %v", err)
	}
	if _, err := Stream(nil, io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) { //nolint:bodyclose // there is none
		t.Fatal(err)
	}
}

func TestUnitReadsRetryWithBackoffAndWritesDoNot(t *testing.T) {
	router := chi.NewRouter()
	var gets, posts atomic.Int32
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, _ *http.Request) {
		if gets.Add(1) < 4 {
			w.WriteHeader([]int{http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusTooManyRequests}[gets.Load()-1])
			return
		}
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	router.Post(APIPrefix+"/floorplans/{id}/approve", func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	c := clientFor(t, router, WithRetry(Retry{MaxAttempts: 4, InitialDelay: 100 * time.Millisecond, MaxDelay: 300 * time.Millisecond}))
	pauses := paused(c)
	r, err := c.API.GetInfoWithResponse(t.Context())
	if err != nil || Check(r.HTTPResponse, r.Body) != nil || gets.Load() != 4 {
		t.Fatalf("GET attempts=%d err=%v", gets.Load(), err)
	}
	// Half of 100, 200 and then the 300 cap, with no jitter added.
	if fmt.Sprint(*pauses) != "[50ms 100ms 150ms]" {
		t.Fatalf("pauses %v", *pauses)
	}
	c.random = func() float64 { return 1 }
	*pauses = nil
	gets.Store(2)
	if _, err := c.API.GetInfoWithResponse(t.Context()); err != nil || fmt.Sprint(*pauses) != "[100ms]" {
		t.Fatalf("full jitter: %v %v", *pauses, err)
	}
	ap, err := c.API.ApproveFloorplanWithResponse(t.Context(), "one", nil, api.ReviewRequest{})
	if err != nil || Check(ap.HTTPResponse, ap.Body) == nil || posts.Load() != 1 {
		t.Fatalf("write attempts=%d err=%v", posts.Load(), err)
	}
}

func TestUnitRetryAfterIsHonouredWithinBounds(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for value, want := range map[string]string{
		"1":                         "[1s]",
		now.Add(time.Second).Format(http.TimeFormat): "[1s]",
		now.Add(-time.Hour).Format(http.TimeFormat):  "[0s]",
		"soon":                                       "[50ms]",
		"3600":                                       "[]",
		"9223372036854775807":                        "[]",
	} {
		t.Run(value, func(t *testing.T) {
			var calls atomic.Int32
			router := chi.NewRouter()
			router.Get(APIPrefix+"/info", func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("Retry-After", value)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				jsonReply(w, http.StatusOK, map[string]any{})
			})
			c := clientFor(t, router)
			c.now = func() time.Time { return now }
			pauses := paused(c)
			r, err := c.API.GetInfoWithResponse(t.Context())
			if err != nil || fmt.Sprint(*pauses) != want {
				t.Fatalf("pauses %v err=%v", *pauses, err)
			}
			if want == "[]" && (Check(r.HTTPResponse, r.Body) == nil || calls.Load() != 1) {
				t.Fatalf("calls=%d", calls.Load())
			}
		})
	}
}

func TestUnitRetryStopsWithTheContext(t *testing.T) {
	router := chi.NewRouter()
	var calls atomic.Int32
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	c := clientFor(t, router)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.API.GetInfoWithResponse(ctx); !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
		t.Fatalf("deadline calls=%d err=%v", calls.Load(), err)
	}
}

func TestUnitExpensiveCallsRetryOnlyWhenTold(t *testing.T) {
	path := OperatorPrefix + "/principals/{type}/{id}/permissions"
	for _, tc := range []struct {
		status     int
		retryAfter string
		calls      int32
	}{
		{http.StatusBadGateway, "", 1},
		{http.StatusServiceUnavailable, "", 1},
		{http.StatusServiceUnavailable, "0", 2},
		{http.StatusTooManyRequests, "0", 2},
	} {
		t.Run(fmt.Sprint(tc.status, tc.retryAfter), func(t *testing.T) {
			var calls atomic.Int32
			router := chi.NewRouter()
			router.Get(path, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					return
				}
				jsonReply(w, http.StatusOK, map[string]any{})
			})
			c := clientFor(t, router)
			paused(c)
			if _, err := c.Operator.GetPrincipalPermissionsWithResponse(t.Context(), operator.GetPrincipalPermissionsParamsPrincipalTypeUser, "u1"); err != nil ||
				calls.Load() != tc.calls {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
	// A transport failure is not retried for an expensive read either.
	var count int
	c, err := New("http://spaceweave.invalid", WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		count++
		return nil, io.ErrUnexpectedEOF
	})}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Operator.GetPrincipalPermissionsWithResponse(t.Context(), operator.GetPrincipalPermissionsParamsPrincipalTypeUser, "u1"); !errors.Is(err, io.ErrUnexpectedEOF) || count != 1 {
		t.Fatalf("attempts=%d err=%v", count, err)
	}
}

// idempotent marks the operation at method and path idempotent until the
// test ends: no operation is yet, but the transport is ready for one.
func idempotent(t *testing.T, method, path string) {
	t.Helper()
	saved := templates[method]
	t.Cleanup(func() { templates[method] = saved })
	marked := make([]template, len(saved))
	copy(marked, saved)
	for i := range marked {
		if marked[i].Path == path {
			marked[i].Idempotent = true
		}
	}
	templates[method] = marked
}

func TestUnitIdempotentWritesRetryWithOneKey(t *testing.T) {
	idempotent(t, http.MethodPut, OperatorPrefix+"/groups/{groupId}")
	var keys, bodies []string
	router := chi.NewRouter()
	router.Put(OperatorPrefix+"/groups/{groupId}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		keys, bodies = append(keys, r.Header.Get(IdempotencyHeader)), append(bodies, string(body))
		if len(keys) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		jsonReply(w, http.StatusOK, map[string]any{"id": "g1", "name": "G", "builtIn": false, "version": 2})
	})
	c := clientFor(t, router)
	paused(c)
	in := operator.GroupInput{Name: "G"}
	r, err := c.Operator.UpdateGroupWithResponse(t.Context(), "g1", &operator.UpdateGroupParams{BasedOn: 1}, in)
	if err != nil || Check(r.HTTPResponse, r.Body) != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] || bodies[0] != bodies[1] || !strings.Contains(bodies[0], `"G"`) {
		t.Fatalf("keys %v bodies %v", keys, bodies)
	}
	keys, bodies = nil, nil
	_, err = c.Operator.UpdateGroupWithResponse(t.Context(), "g1", &operator.UpdateGroupParams{BasedOn: 1}, in,
		func(_ context.Context, r *http.Request) error { r.Header.Set(IdempotencyHeader, "mine"); return nil })
	if err != nil || keys[0] != "mine" || keys[1] != "mine" {
		t.Fatalf("caller's key: %v %v", keys, err)
	}
	// A body that can't be read again is not sent again.
	req := httptest.NewRequest(http.MethodPut, "/x", io.NopCloser(strings.NewReader("x")))
	req.GetBody = nil
	if retryable(req, Operation{Idempotent: true}, nil, io.ErrUnexpectedEOF) {
		t.Fatal("unreplayable body retried")
	}
	req.GetBody = func() (io.ReadCloser, error) { return nil, io.ErrUnexpectedEOF }
	c2, _ := New("http://spaceweave.invalid", WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrClosedPipe
	})}))
	paused(c2)
	if _, err := c2.retry.do(c2, req, c2.http, Operation{Idempotent: true}); !errors.Is(err, io.ErrUnexpectedEOF) { //nolint:bodyclose // none comes back
		t.Fatalf("replay failure: %v", err)
	}
}

func TestUnitExpensiveCallsRunOneAtATime(t *testing.T) {
	router := chi.NewRouter()
	router.Post(APIPrefix+"/policy-simulator", func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	c := clientFor(t, router)
	// A raw call holds its slot until its body is closed.
	held, err := c.API.SimulatePolicy(t.Context(), nil, api.SimulatePolicyJSONRequestBody{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.API.SimulatePolicyWithResponse(ctx, nil, api.SimulatePolicyJSONRequestBody{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second expensive call: %v", err)
	}
	// Standard calls are not held up.
	if _, err := c.API.GetInfoWithResponse(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = held.Body.Close()
	_ = held.Body.Close()
	if _, err := c.API.SimulatePolicyWithResponse(t.Context(), nil, api.SimulatePolicyJSONRequestBody{}); err != nil {
		t.Fatalf("after release: %v", err)
	}
	// With no limit, both run.
	c = clientFor(t, router, WithConcurrency(CostExpensive, 0))
	held, err = c.API.SimulatePolicy(t.Context(), nil, api.SimulatePolicyJSONRequestBody{})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Body.Close() //nolint:errcheck // test cleanup
	if _, err := c.API.SimulatePolicyWithResponse(t.Context(), nil, api.SimulatePolicyJSONRequestBody{}); err != nil {
		t.Fatalf("unlimited: %v", err)
	}
}

func TestUnitTimeoutsByCostClass(t *testing.T) {
	c, err := New("http://localhost", WithHTTPClient(&http.Client{Timeout: 7 * time.Second}))
	if err != nil || c.timeouts[CostStandard] != 7*time.Second || c.timeouts[CostExpensive] != 5*time.Minute {
		t.Fatalf("%v %v", c.timeouts, err)
	}
	router := chi.NewRouter()
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	c = clientFor(t, router, WithTimeout(CostStandard, 20*time.Millisecond), WithRetry(Retry{MaxAttempts: 1}))
	if _, err := c.API.GetInfoWithResponse(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	c = clientFor(t, router, WithTimeout(CostStandard, 0), WithHTTPClient(&http.Client{Timeout: time.Millisecond}))
	if c.timeouts[CostStandard] != 0 {
		t.Fatal("an explicit timeout wins over the HTTP client's")
	}
}

func TestUnitLookup(t *testing.T) {
	for _, tc := range []struct{ method, path, id string }{
		{"GET", "/api/v1/floorplans", "listFloorplans"},
		{"GET", "/api/v1/floorplans/p1", "getFloorplan"},
		{"POST", "/api/v1/floorplans/p1/edit/publish", "publishFloorplanEdit"},
		{"GET", "/api/v1/branding/theme.css", "getBrandingTheme"},
		{"GET", "/api/v1/branding/assets/abc", "getBrandingAsset"},
		{"GET", "/operator/v1/groups", "listGroups"},
		{"GET", "/api/v1/floorplans/", ""},
		{"GET", "/api/v1/nothing", ""},
		{"PATCH", "/api/v1/floorplans/p1", ""},
	} {
		op := Lookup(tc.method, tc.path)
		if op.ID != tc.id || op.Cost == "" {
			t.Errorf("%s %s: %+v", tc.method, tc.path, op)
		}
	}
	if op := Lookup("POST", "/api/v1/floorplans"); op.Cost != CostExpensive || op.API != "api" {
		t.Fatalf("upload: %+v", op)
	}
}

func TestUnitPages(t *testing.T) {
	var calls atomic.Int32
	router := chi.NewRouter()
	router.Get(APIPrefix+"/floorplans", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		cursor := r.URL.Query().Get("cursor")
		page := map[string]any{"plans": []any{map[string]any{"id": "first"}}, "nextCursor": "next"}
		switch cursor {
		case "next":
			page = map[string]any{"plans": []any{map[string]any{"id": "second"}}}
		case "loop":
			page["nextCursor"] = "loop"
		case "gone":
			jsonReply(w, http.StatusNotFound, map[string]any{})
			return
		case "empty":
			w.WriteHeader(http.StatusOK)
			return
		}
		jsonReply(w, http.StatusOK, page)
	})
	router.Get(OperatorPrefix+"/events", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("cursor") {
		case "":
			jsonReply(w, http.StatusOK, map[string]any{"events": []any{map[string]any{"event": map[string]any{"id": "e2"}}}, "next": "older"})
		case "gone":
			jsonReply(w, http.StatusForbidden, map[string]any{})
		case "empty":
			w.WriteHeader(http.StatusOK)
		default:
			jsonReply(w, http.StatusOK, map[string]any{"events": []any{map[string]any{"event": map[string]any{"id": "e1"}}}})
		}
	})
	c := clientFor(t, router)
	ids := func(seq func(func(string, error) bool)) (string, error) {
		var out []string
		var last error
		for id, err := range seq {
			if err != nil {
				last = err
				continue
			}
			out = append(out, id)
		}
		return strings.Join(out, ","), last
	}
	plans := func(params *api.ListFloorplansParams) func(func(string, error) bool) {
		return func(yield func(string, error) bool) {
			for p, err := range c.Floorplans(t.Context(), params) {
				if !yield(p.Id, err) {
					return
				}
			}
		}
	}
	seq := plans(nil)
	for range 2 { // the same sequence walks from the start each time
		if got, err := ids(seq); got != "first,second" || err != nil {
			t.Fatalf("%s %v", got, err)
		}
	}
	calls.Store(0)
	for range c.Floorplans(t.Context(), nil) {
		break
	}
	if calls.Load() != 1 {
		t.Fatal("iterator requested another page after break")
	}
	for cursor, want := range map[string]error{"loop": ErrPagination, "gone": ErrNotFound, "empty": ErrNoResponse} {
		if _, err := ids(plans(&api.ListFloorplansParams{Cursor: &cursor})); !errors.Is(err, want) {
			t.Errorf("%s: %v", cursor, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, err := range c.Floorplans(ctx, nil) {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation=%v", err)
		}
	}
	events := func(params *operator.ListEventsParams) func(func(string, error) bool) {
		return func(yield func(string, error) bool) {
			for e, err := range c.Events(ctx, params) {
				if !yield(e.Event.Id, err) {
					return
				}
			}
		}
	}
	ctx = t.Context()
	if got, err := ids(events(nil)); got != "e2,e1" || err != nil {
		t.Fatalf("events %s %v", got, err)
	}
	for cursor, want := range map[string]error{"gone": ErrForbidden, "empty": ErrNoResponse} {
		if _, err := ids(events(&operator.ListEventsParams{Cursor: &cursor})); !errors.Is(err, want) {
			t.Errorf("events %s: %v", cursor, err)
		}
	}
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	for _, err := range c.Events(cancelled, nil) {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("events cancellation=%v", err)
		}
	}
}

func TestUnitRedirectsConfineSecretsAndWrites(t *testing.T) {
	var leaked atomic.Int32
	outside := chi.NewRouter()
	outside.Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("credential leaked")
		}
		jsonReply(w, http.StatusOK, map[string]any{})
	}))
	external := httptest.NewServer(outside)
	defer external.Close()
	for _, location := range []string{external.URL + APIPrefix + "/info", OperatorPrefix + "/runtime"} {
		t.Run(location, func(t *testing.T) {
			router := chi.NewRouter()
			router.Get(APIPrefix+"/info", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, location, http.StatusFound)
			})
			c := clientFor(t, router, WithToken("secret"))
			r, err := c.API.GetInfoWithResponse(t.Context())
			if err != nil || r.StatusCode() != http.StatusFound || Check(r.HTTPResponse, r.Body) == nil {
				t.Fatalf("redirect=%v", err)
			}
		})
	}
	if leaked.Load() != 0 {
		t.Fatal("out-of-scope redirect was followed")
	}
	router := chi.NewRouter()
	var writes atomic.Int32
	router.Post(APIPrefix+"/floorplans/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		http.Redirect(w, r, APIPrefix+"/floorplans/second/approve", http.StatusTemporaryRedirect)
	})
	router.Get(APIPrefix+"/me", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, APIPrefix+"/me", http.StatusFound)
	})
	c := clientFor(t, router)
	if _, err := c.API.ApproveFloorplanWithResponse(t.Context(), "one", nil, api.ReviewRequest{}); err != nil || writes.Load() != 1 {
		t.Fatalf("redirect repeated mutation: writes=%d err=%v", writes.Load(), err)
	}
	// An endless redirect stops after ten hops, and a caller's own policy
	// still applies.
	if r, err := c.API.GetMeWithResponse(t.Context()); err != nil || r.StatusCode() != http.StatusFound {
		t.Fatalf("loop: %v", err)
	}
	refuse := errors.New("no redirects")
	server := httptest.NewServer(router)
	defer server.Close()
	c, err := New(server.URL, WithHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return refuse }}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.API.GetMeWithResponse(t.Context()); !errors.Is(err, refuse) {
		t.Fatalf("caller's policy: %v", err)
	}
}

func TestUnitClientConfigurationAndScope(t *testing.T) {
	for _, endpoint := range []string{"not a URL", "ftp://example.com", "http://name:secret@example.com", "http://example.com/path", "http://example.com?", "http://example.com#fragment"} {
		t.Run(endpoint, func(t *testing.T) {
			if _, err := New(endpoint); !errors.Is(err, ErrEndpoint) {
				t.Fatalf("endpoint accepted: %v", err)
			}
		})
	}
	if _, err := New("http://localhost", WithHTTPClient(nil)); !errors.Is(err, ErrInput) {
		t.Fatalf("nil client=%v", err)
	}
	if _, err := New("http://localhost", WithRetry(Retry{})); !errors.Is(err, ErrInput) {
		t.Fatalf("invalid retry=%v", err)
	}
	router := chi.NewRouter()
	router.Get(APIPrefix+"/info", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("a caller's own credential was sent")
		}
		jsonReply(w, http.StatusOK, map[string]any{})
	})
	c := clientFor(t, router)
	r, err := c.API.GetInfoWithResponse(t.Context(), func(_ context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer inappropriate")
		return nil
	})
	if err != nil || Check(r.HTTPResponse, r.Body) != nil {
		t.Fatal(err)
	}
	_, err = c.API.GetInfoWithResponse(t.Context(), func(_ context.Context, r *http.Request) error {
		r.URL, _ = url.Parse("http://elsewhere.invalid/api/v1/info")
		return nil
	})
	if !errors.Is(err, ErrScope) {
		t.Fatalf("scope bypass=%v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUnitTransportFailureRetriesOnlyReads(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			var count int
			httpClient := &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					count++
					return nil, io.ErrUnexpectedEOF
				}),
			}
			c, err := New("http://spaceweave.invalid", WithHTTPClient(httpClient), WithRetry(Retry{MaxAttempts: 3}))
			if err != nil {
				t.Fatal(err)
			}
			paused(c)
			if method == http.MethodGet {
				_, err = c.API.GetInfoWithResponse(t.Context())
			} else {
				_, err = c.API.ApproveFloorplanWithResponse(t.Context(), "one", nil, api.ReviewRequest{})
			}
			want := 1
			if method == http.MethodGet {
				want = 3
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) || count != want {
				t.Fatalf("attempts=%d want=%d err=%v", count, want, err)
			}
		})
	}
}

func TestUnitWait(t *testing.T) {
	if err := wait(t.Context(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := wait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if v := jitter(); v < 0 || v >= 1 {
		t.Fatal(v)
	}
}

func ExampleClient_Floorplans() {
	// Use a server origin, then iterate lazily through the public REST API.
	client, err := New("https://spaceweave.example.com", WithToken("swp_example"))
	if err != nil {
		panic(err)
	}
	for floorplan, err := range client.Floorplans(context.Background(), nil) {
		if err != nil {
			break
		}
		fmt.Println(floorplan.Id)
	}
}

func ExampleCheck() {
	client, err := New("https://spaceweave.example.com", WithToken("swp_example"))
	if err != nil {
		panic(err)
	}
	r, err := client.API.GetFloorplanWithResponse(context.Background(), "plan-1")
	if err != nil {
		return // the request was not answered
	}
	if err := Check(r.HTTPResponse, r.Body); errors.Is(err, ErrNotFound) {
		fmt.Println("no such plan")
		return
	}
	fmt.Println(r.JSON200.Status)
}
