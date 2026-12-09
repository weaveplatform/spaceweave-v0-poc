package operations

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/weaveplatform/spaceweave/api"
	domain "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/gateway/ratelimit"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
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

// LIVE-04 (#126) deletes this test with the stub it covers.
func TestUnitStreamRuntimeResourcesNotYet(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/operator/v1/runtime/resources", nil))
	if w.Code != http.StatusNotImplemented || !strings.Contains(w.Body.String(), "not-implemented") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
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
