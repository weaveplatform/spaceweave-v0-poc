package operations

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/weaveplatform/spaceweave/api"
	domain "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/gateway/ratelimit"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/resources"
)

type reader struct {
	entries []domain.Entry
	err     error
}

func (r reader) List() ([]domain.Entry, error) { return r.entries, r.err }

func TestUnitRuntimeSurface(t *testing.T) {
	statuses := []domain.Status{
		domain.Queued,
		domain.Converting,
		domain.Tracing,
		domain.Draft,
		domain.Approved,
		domain.Failed,
	}
	location := "s3://plans/spaceweave"
	var entries []domain.Entry
	for _, status := range statuses {
		entries = append(entries, domain.Entry{Status: status})
	}
	s := &Server{
		Plans:   reader{entries: entries},
		Version: "test",
		Tracer:  "auto",
		Workers: 2,
		Storage: operator.Storage{Backend: operator.S3, Location: &location, SignedUrls: true},
	}
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"operator", "operator-secret", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/operator/v1/runtime", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if w.Code == 200 {
				var value map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
					t.Fatal(err)
				}
				if value["version"] != "test" || value["workers"] != float64(2) {
					t.Fatal(value)
				}
				storage := value["storage"].(map[string]any)
				if storage["backend"] != "s3" || storage["location"] != location || storage["signedUrls"] != true {
					t.Fatal(storage)
				}
				queue := value["queue"].(map[string]any)
				for _, status := range statuses {
					if queue[string(status)] != float64(1) {
						t.Fatal(queue)
					}
				}
				doc, err := openapi3.NewLoader().LoadFromData(api.Operator)
				if err != nil {
					t.Fatal(err)
				}
				if err := doc.Components.Schemas["Runtime"].Value.VisitJSON(value); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	s.Plans = reader{err: errors.New("/private/state: credential")}
	req := httptest.NewRequest(http.MethodGet, "/operator/v1/runtime", nil)
	req.Header.Set("Authorization", "Bearer operator-secret")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != 503 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestUnitExpensiveOperationsAreRateLimited(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limits := ratelimit.Limits{Standard: ratelimit.Rate{Requests: 100, Per: time.Minute}, Expensive: ratelimit.Rate{Requests: 1, Per: time.Minute}}
	h := (&Server{RateLimit: ratelimit.New(limits, func() time.Time { return now }).Middleware}).Handler()
	call := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/operator/v1/event-subscriptions/s1/deliveries/d1/redeliver", nil))
		return w
	}
	// Without the events module the route answers 404, but it has spent
	// the caller's only expensive request.
	if w := call(); w.Code != http.StatusNotFound {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	w := call()
	if w.Code != http.StatusTooManyRequests || w.Header().Get("RateLimit-Policy") != `"expensive";q=1;w=60` {
		t.Fatalf("second: %d %v", w.Code, w.Header())
	}
}

func TestUnitRuntimeResourcesContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromData(api.Operator)
	if err != nil {
		t.Fatal(err)
	}
	problems := func(path string) map[string]bool {
		codes := map[string]bool{}
		for code := range doc.Paths.Find(path).Get.Responses.Map() {
			if code != "200" {
				codes[code] = true
			}
		}
		return codes
	}
	runtime, resources := problems("/runtime"), problems("/runtime/resources")
	if len(runtime) != len(resources) {
		t.Fatalf("problem responses differ: %v and %v", runtime, resources)
	}
	for code := range runtime {
		if !resources[code] {
			t.Fatalf("/runtime/resources lacks %s", code)
		}
	}
	content := doc.Paths.Find("/runtime/resources").Get.Responses.Status(200).Value.Content
	if len(content) != 1 || content.Get("text/event-stream") == nil {
		t.Fatalf("200 content: %v", content)
	}

	// Walk every property by dotted name, so a property added later is
	// held to the nullable list too rather than slipping past it.
	reading := doc.Components.Schemas["RuntimeReading"].Value
	nullable := map[string]bool{}
	required := map[string][]string{"": reading.Required}
	var walk func(prefix string, s *openapi3.Schema)
	walk = func(prefix string, s *openapi3.Schema) {
		for name, prop := range s.Properties {
			path := prefix + name
			if prop.Value.Nullable {
				nullable[path] = true
			}
			if len(prop.Value.Properties) > 0 {
				required[path] = prop.Value.Required
				walk(path+".", prop.Value)
			}
		}
	}
	walk("", reading)
	wantNullable := []string{"memory.inUse", "container", "container.memoryLimit", "cpu.percent"}
	if len(nullable) != len(wantNullable) {
		t.Fatalf("nullable: %v", nullable)
	}
	for _, path := range wantNullable {
		if !nullable[path] {
			t.Fatalf("%s is not nullable: %v", path, nullable)
		}
	}
	wantRequired := map[string][]string{
		"":          {"at", "memory", "cleanup", "cpu", "tasks"},
		"memory":    {"inUse", "fromSystem", "forData"},
		"container": {"memoryUsed", "memoryLimit"},
		"cleanup":   {"runs", "lastPauseMs"},
		"cpu":       {"percent", "cores"},
	}
	if len(required) != len(wantRequired) {
		t.Fatalf("required: %v", required)
	}
	for path, want := range wantRequired {
		if strings.Join(required[path], ",") != strings.Join(want, ",") {
			t.Fatalf("%q requires %v, want %v", path, required[path], want)
		}
	}
	end := doc.Components.Schemas["RuntimeStreamEnd"].Value
	if strings.Join(end.Required, ",") != "reason" {
		t.Fatalf("RuntimeStreamEnd requires %v", end.Required)
	}
}

// fakeResources gives each subscriber its own channel, which the test takes
// from subscribed to feed, and reports each unsubscribe on gone.
type fakeResources struct {
	subscribed chan chan resources.Reading
	gone       chan struct{}

	mu           sync.Mutex
	unsubscribes int
}

func newFakeResources() *fakeResources {
	return &fakeResources{
		subscribed: make(chan chan resources.Reading, 8),
		gone:       make(chan struct{}, 8),
	}
}

func (f *fakeResources) Subscribe() (<-chan resources.Reading, func()) {
	ch := make(chan resources.Reading, 1)
	f.subscribed <- ch
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			f.mu.Lock()
			f.unsubscribes++
			f.mu.Unlock()
			f.gone <- struct{}{}
		})
	}
}

func (f *fakeResources) unsubscribed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.unsubscribes
}

// channel is the oldest subscriber's channel. A stream subscribes before it
// writes retry, so once a test has read retry its channel is here.
func (f *fakeResources) channel(t *testing.T) chan resources.Reading {
	t.Helper()
	select {
	case ch := <-f.subscribed:
		return ch
	default:
		t.Fatal("no subscriber")
		return nil
	}
}

func (f *fakeResources) waitGone(t *testing.T) {
	t.Helper()
	select {
	case <-f.gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not unsubscribe")
	}
}

// streamServer serves s over a real connection, so a client that hangs up
// really disconnects, signed in as the user X-Test-User names.
func streamServer(t *testing.T, s *Server) string {
	t.Helper()
	h := s.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user := r.Header.Get("X-Test-User"); user != "" {
			r = r.WithContext(kernel.WithPrincipal(r.Context(), kernel.Principal{ID: user, Kind: kernel.KindUser}))
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

type openedStream struct {
	res    *http.Response
	body   *bufio.Reader
	cancel context.CancelFunc
}

// openStream opens the readings stream as user. Its cleanup runs before the
// server's, which waits for every open request to finish.
func openStream(t *testing.T, base, user string) openedStream {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/operator/v1/runtime/resources", nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	req.Header.Set("X-Test-User", user)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = res.Body.Close()
	})
	return openedStream{res: res, body: bufio.NewReader(res.Body), cancel: cancel}
}

// next reads one event, without the blank line that ends it.
func (st openedStream) next(t *testing.T) string {
	t.Helper()
	var lines []string
	for {
		line, err := st.body.ReadString('\n')
		if err != nil {
			t.Fatalf("reading an event after %q: %v", lines, err)
		}
		if line = strings.TrimSuffix(line, "\n"); line == "" {
			return strings.Join(lines, "\n")
		}
		lines = append(lines, line)
	}
}

func (st openedStream) closed(t *testing.T) {
	t.Helper()
	if rest, err := io.ReadAll(st.body); err != nil || len(rest) != 0 {
		t.Fatalf("the stream went on: %q %v", rest, err)
	}
}

func (st openedStream) opened(t *testing.T) {
	t.Helper()
	if st.res.StatusCode != http.StatusOK {
		t.Fatalf("HTTP %d", st.res.StatusCode)
	}
	if ev := st.next(t); ev != "retry: 3000" {
		t.Fatalf("first event %q", ev)
	}
}

func TestUnitResourceStreamSendsReadings(t *testing.T) {
	fake := newFakeResources()
	st := openStream(t, streamServer(t, &Server{Resources: fake}), "a")
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-store",
		"X-Accel-Buffering": "no",
	} {
		if got := st.res.Header.Get(name); got != want {
			t.Fatalf("%s: %q, want %q", name, got, want)
		}
	}
	st.opened(t)

	doc, err := openapi3.NewLoader().LoadFromData(api.Operator)
	if err != nil {
		t.Fatal(err)
	}
	schema := doc.Components.Schemas["RuntimeReading"].Value
	at := time.Date(2026, 12, 9, 12, 0, 1, 0, time.UTC)
	inUse, percent := int64(158334976), 7.4
	outside := resources.Reading{
		At: at, InUse: &inUse, FromSystem: 61000000, ForData: 39845888,
		CleanupRuns: 212, LastPause: 300 * time.Microsecond, Cores: 10, Tasks: 41,
	}
	uncapped := resources.Reading{
		At: at.Add(time.Second), FromSystem: 62000000, ForData: 40000000,
		Container: &resources.Container{Used: 158334976}, CPUPercent: &percent,
		CleanupRuns: 213, Cores: 10, Tasks: 40,
	}
	ch := fake.channel(t)
	var events []map[string]any
	for _, r := range []resources.Reading{outside, uncapped} {
		ch <- r
		ev := st.next(t)
		t.Logf("event:\n%s", ev)
		lines := strings.Split(ev, "\n")
		if len(lines) != 3 || lines[0] != "event: reading" ||
			lines[1] != "id: "+strconv.FormatInt(r.At.UnixMilli(), 10) ||
			!strings.HasPrefix(lines[2], "data: ") {
			t.Fatalf("event %q", ev)
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[2], "data: ")), &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.VisitJSON(value); err != nil {
			t.Fatalf("%v: %s", err, ev)
		}
		events = append(events, value)
	}

	first, second := events[0], events[1]
	if _, ok := first["container"]; ok {
		t.Fatalf("a server outside a container sent one: %v", first)
	}
	memory, cpu := first["memory"].(map[string]any), first["cpu"].(map[string]any)
	if memory["inUse"] != float64(inUse) || memory["forData"] != float64(39845888) ||
		cpu["percent"] != nil || first["at"] != "2026-12-09T12:00:01Z" ||
		first["cleanup"].(map[string]any)["lastPauseMs"] != 0.3 {
		t.Fatalf("first: %v", first)
	}
	container, ok := second["container"].(map[string]any)
	if limit, present := container["memoryLimit"]; !ok || !present || limit != nil ||
		container["memoryUsed"] != float64(158334976) {
		t.Fatalf("second container: %v", second["container"])
	}
	memory, cpu = second["memory"].(map[string]any), second["cpu"].(map[string]any)
	if inUse, present := memory["inUse"]; !present || inUse != nil || cpu["percent"] == nil {
		t.Fatalf("second: %v", second)
	}
}

func TestUnitResourceStreamEndsAfterLimit(t *testing.T) {
	fake := newFakeResources()
	st := openStream(t, streamServer(t, &Server{Resources: fake, StreamLimit: 50 * time.Millisecond}), "a")
	st.opened(t)
	if ev := st.next(t); ev != "event: end\ndata: {\"reason\":\"time-limit\"}" {
		t.Fatalf("event %q", ev)
	}
	st.closed(t)
	fake.waitGone(t)
}

func TestUnitResourceStreamEndsOnShutdown(t *testing.T) {
	fake := newFakeResources()
	done := make(chan struct{})
	st := openStream(t, streamServer(t, &Server{Resources: fake, Done: done}), "a")
	st.opened(t)
	start := time.Now()
	close(done)
	if ev := st.next(t); ev != "event: end\ndata: {\"reason\":\"shutdown\"}" {
		t.Fatalf("event %q", ev)
	}
	st.closed(t)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("ended %v after shutdown", elapsed)
	}
	fake.waitGone(t)
}

func TestUnitResourceStreamReleasesOnDisconnect(t *testing.T) {
	fake := newFakeResources()
	base := streamServer(t, &Server{Resources: fake})
	st := openStream(t, base, "a")
	st.opened(t)
	st.cancel()
	fake.waitGone(t)
	if n := fake.unsubscribed(); n != 1 {
		t.Fatalf("%d unsubscribes", n)
	}
	// The slot is given back before unsubscribing, so both fit now.
	openStream(t, base, "a").opened(t)
	openStream(t, base, "a").opened(t)
}

func TestUnitResourceStreamThirdIsRefused(t *testing.T) {
	base := streamServer(t, &Server{Resources: newFakeResources()})
	openStream(t, base, "a").opened(t)
	openStream(t, base, "a").opened(t)
	third := openStream(t, base, "a")
	body, err := io.ReadAll(third.body)
	if err != nil {
		t.Fatal(err)
	}
	if third.res.StatusCode != http.StatusTooManyRequests || third.res.Header.Get("Retry-After") != "5" ||
		third.res.Header.Get("Content-Type") != "application/problem+json" ||
		!strings.Contains(string(body), `"type":"urn:spaceweave:problem:too-many-streams"`) {
		t.Fatalf("third: %d %v %s", third.res.StatusCode, third.res.Header, body)
	}
	openStream(t, base, "b").opened(t)
}

func TestUnitResourceStreamWithoutSampler(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/operator/v1/runtime/resources", nil))
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "problem:not-found") ||
		!strings.Contains(w.Body.String(), "Runtime readings are not served here.") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestUnitResourceStreamEndsWhenReadingsClose(t *testing.T) {
	fake := newFakeResources()
	st := openStream(t, streamServer(t, &Server{Resources: fake}), "a")
	st.opened(t)
	close(fake.channel(t))
	st.closed(t)
	fake.waitGone(t)
}

// failingWriter fails every write from the failFrom'th on, as a connection
// does once its client has gone.
type failingWriter struct {
	header           http.Header
	writes, failFrom int
}

func (w *failingWriter) Header() http.Header { return w.header }
func (w *failingWriter) WriteHeader(int)     {}
func (w *failingWriter) Flush()              {}
func (w *failingWriter) Write(b []byte) (int, error) {
	if w.writes++; w.writes >= w.failFrom {
		return 0, errors.New("connection reset")
	}
	return len(b), nil
}

func TestUnitResourceStreamEndsWhenClientGoes(t *testing.T) {
	ctx := kernel.WithPrincipal(context.Background(), kernel.Principal{ID: "a", Kind: kernel.KindUser})
	for name, tc := range map[string]struct {
		w       http.ResponseWriter
		reading bool
	}{
		"retry write": {w: &failingWriter{header: http.Header{}, failFrom: 1}},
		// Hiding the recorder's Flush makes the flush fail.
		"retry flush":   {w: struct{ http.ResponseWriter }{httptest.NewRecorder()}},
		"reading write": {w: &failingWriter{header: http.Header{}, failFrom: 2}, reading: true},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeResources()
			s := &Server{Resources: fake}
			res, err := s.StreamRuntimeResources(ctx, operator.StreamRuntimeResourcesRequestObject{})
			if err != nil {
				t.Fatal(err)
			}
			visited := make(chan error, 1)
			go func() { visited <- res.VisitStreamRuntimeResourcesResponse(tc.w) }()
			if tc.reading {
				(<-fake.subscribed) <- resources.Reading{At: time.Now()}
			}
			select {
			case err := <-visited:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the stream did not end")
			}
			s.streamsMu.Lock()
			defer s.streamsMu.Unlock()
			if len(s.streams) != 0 || fake.unsubscribed() != 1 {
				t.Fatalf("streams %v, %d unsubscribes", s.streams, fake.unsubscribed())
			}
		})
	}
}

func TestUnitStreamCallerMatchesRateLimiter(t *testing.T) {
	bg := context.Background()
	request := kernel.WithRequest(bg, kernel.Request{SourceIP: "192.0.2.1"})
	for want, ctx := range map[string]context.Context{
		"user:u1":        kernel.WithPrincipal(bg, kernel.Principal{ID: "u1", Kind: kernel.KindUser}),
		"application:t1": kernel.WithPrincipal(bg, kernel.Principal{ID: "t1", Kind: kernel.KindApplication}),
		"ip:192.0.2.1":   kernel.WithPrincipal(request, kernel.Principal{Kind: kernel.KindAnonymous}),
		"ip:unknown":     bg,
	} {
		if got := streamCaller(ctx); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
}
