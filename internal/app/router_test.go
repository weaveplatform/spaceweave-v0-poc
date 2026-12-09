package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/telemetry"
)

func testRoutes(paths ...string) http.Handler {
	r := chi.NewRouter()
	for _, p := range paths {
		r.HandleFunc(p, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	}
	return r
}

// people is an authenticator over fixed bearer tokens, each the principal
// it names; anonymous viewing is on when anonymous is.
type people struct {
	tokens    map[string]idapi.Principal
	anonymous bool
}

func (p people) Session(context.Context, string) (idapi.Principal, error) {
	return idapi.Principal{}, idapi.ErrUnauthenticated
}

func (p people) Token(_ context.Context, secret string) (idapi.Principal, error) {
	if pr, ok := p.tokens[secret]; ok {
		return pr, nil
	}
	return idapi.Principal{}, idapi.ErrUnauthenticated
}

func (p people) Anonymous(context.Context) (idapi.Principal, error) {
	pr := idapi.Principal{Kind: idapi.KindAnonymous, Via: idapi.ViaAnonymous}
	if p.anonymous {
		return holding(pr, idapi.PlansView), nil
	}
	return holding(pr), nil
}

// holding is p with an identity policy allowing caps' actions everywhere.
func holding(p idapi.Principal, caps ...idapi.Capability) idapi.Principal {
	p.Policies = []kernel.Policy{{Name: "Capabilities", Kind: kernel.KindIdentity, Document: kernel.CapabilityDocument(caps)}}
	p.Actions = policy.Coarse(p.Policies)
	p.Capabilities = policy.CapabilitiesOf(p.Actions)
	return p
}

func who(caps ...idapi.Capability) idapi.Principal {
	return holding(idapi.Principal{ID: "u", Kind: idapi.KindUser, Via: idapi.ViaToken}, caps...)
}

func site(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	generated := filepath.Join(dir, "generated")
	if err := os.Mkdir(generated, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html": "viewer", "login.html": "sign in", "admin.html": "admin",
		"generated/catalog.json": `{"plans":[]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, generated
}

func TestUnitRouterEnforcesTheAccessPolicy(t *testing.T) {
	dir, generated := site(t)
	auth := people{tokens: map[string]idapi.Principal{
		"viewer": who(idapi.PlansView),
		"editor": who(idapi.PlansView, idapi.PlansEdit),
		"admin":  who(idapi.Capabilities...),
		"places": who(idapi.PlacesManage),
	}}
	router := Router(dir, generated, nil, testRoutes("/api/info", "/api/plans/{id}/approve"), Surfaces{
		Product: testRoutes("/api/v1/info", "/api/v1/setup", "/api/v1/me", "/api/v1/branding",
			"/api/v1/floorplans", "/api/v1/floorplans/{id}/approve"),
		Operator: testRoutes("/operator/v1/runtime", "/operator/v1/sites", "/operator/v1/users", "/operator/v1/branding"),
		Identity: auth,
	})
	for _, tc := range []struct {
		name, method, path, credential string
		want                           int
	}{
		{"health is public", "GET", "/healthz", "", 200},
		{"sign-in page is public", "GET", "/login.html", "", 200},
		{"setup is public", "GET", "/api/v1/setup", "", 200},
		{"brand is public", "GET", "/api/v1/branding", "", 200},
		{"viewer needs sign-in", "GET", "/", "", 401},
		{"plans need sign-in", "GET", "/api/v1/info", "", 401},
		{"me needs sign-in", "GET", "/api/v1/me", "", 401},
		{"admin page needs sign-in", "GET", "/admin.html", "", 401},
		{"revoked token is refused", "GET", "/login.html", "revoked", 401},
		{"viewer views", "GET", "/", "viewer", 200},
		{"viewer reads plans", "GET", "/api/v1/info", "viewer", 200},
		{"viewer can't upload", "POST", "/api/v1/floorplans", "viewer", 403},
		{"editor uploads", "POST", "/api/v1/floorplans", "editor", 200},
		{"editor can't approve", "POST", "/api/v1/floorplans/x/approve", "editor", 403},
		{"editor can't approve on the old route", "POST", "/api/plans/x/approve", "editor", 403},
		{"admin approves", "POST", "/api/v1/floorplans/x/approve", "admin", 200},
		{"generated needs sign-in", "GET", "/generated/catalog.json", "", 401},
		{"generated for viewers", "GET", "/generated/catalog.json", "viewer", 200},
		{"encoded directory cannot bypass", "GET", "/%67enerated/catalog.json", "", 401},
		{"encoded slash cannot bypass", "GET", "/generated%2Fcatalog.json", "", 401},
		{"case alias cannot bypass", "GET", "/GENERATED/catalog.json", "", 401},
		{"duplicate slash cannot bypass", "GET", "//generated/catalog.json", "", 401},
		{"dot segments cannot reach a public name", "GET", "/generated/../login.html/../generated/catalog.json", "", 401},
		{"viewer can't operate", "GET", "/operator/v1/runtime", "viewer", 403},
		{"places manager manages places", "GET", "/operator/v1/sites", "places", 200},
		{"places manager can't manage people", "GET", "/operator/v1/users", "places", 403},
		{"places manager can't rebrand", "GET", "/operator/v1/branding", "places", 403},
		{"admin manages people", "GET", "/operator/v1/users", "admin", 200},
		{"admin reads runtime", "GET", "/operator/v1/runtime", "admin", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Host = "localhost"
			if tc.credential != "" {
				req.Header.Set("Authorization", "Bearer "+tc.credential)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestUnitRouterSendsBrowsersToSignIn(t *testing.T) {
	dir, generated := site(t)
	router := Router(dir, generated, nil, testRoutes(), Surfaces{Identity: people{}})
	req := httptest.NewRequest(http.MethodGet, "/admin.html?x=1", nil)
	req.Host = "localhost"
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login.html?next=%2Fadmin.html%3Fx%3D1" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestUnitRouterLetsAnyoneViewWhenAllowed(t *testing.T) {
	dir, generated := site(t)
	router := Router(dir, generated, nil, testRoutes(), Surfaces{
		Product:  testRoutes("/api/v1/floorplans"),
		Identity: people{anonymous: true},
	})
	for path, want := range map[string]int{"/": 200, "/generated/catalog.json": 200} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "localhost"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/floorplans", strings.NewReader("{}"))
	req.Host = "localhost"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d", w.Code)
	}
}

func TestUnitCheckRetired(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if err := CheckRetired(getenv); err != nil {
		t.Fatal(err)
	}
	env["SPACEWEAVE_OPERATOR_TOKEN"] = "x"
	if err := CheckRetired(getenv); !errors.Is(err, ErrRetired) || !strings.Contains(err.Error(), "SPACEWEAVE_OPERATOR_TOKEN") {
		t.Fatal(err)
	}
}

func TestUnitRouterInstrumentsTheAPIsOnly(t *testing.T) {
	dir, generated := site(t)
	h := Router(dir, generated, nil, testRoutes("/api/info"), Surfaces{
		Product: testRoutes("/api/v1/x"), Operator: testRoutes("/operator/v1/x"), SSO: testRoutes("/auth/x"), Identity: people{},
		Telemetry: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Test-Instrumented", "1")
				next.ServeHTTP(w, r)
			})
		},
	})
	for path, want := range map[string]string{
		"/api/v1": "1", "/api/v1/x": "1", "/operator/v1": "1", "/operator/v1/x": "1",
		"/api": "", "/api/info": "", "/auth/x": "", "/index.html": "",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "localhost"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if got := w.Header().Get("X-Test-Instrumented"); got != want {
			t.Errorf("%s marker %q, want %q", path, got, want)
		}
	}
}

func TestUnitRouterRecordsBoundedTelemetryRoutes(t *testing.T) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "OTEL_") {
			t.Setenv(key, "")
		}
	}
	exports := make(chan []byte, 1)
	receiver := chi.NewRouter()
	receiver.Post("/v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read metrics: %v", err)
		}
		exports <- body
		w.Header().Set("Content-Type", "application/x-protobuf")
	})
	receiver.Post("/v1/traces", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
	})
	srv := httptest.NewServer(receiver)
	defer srv.Close()
	tel, err := telemetry.Start(t.Context(), telemetry.Options{Endpoint: srv.URL, Service: "router-test"})
	if err != nil {
		t.Fatal(err)
	}
	spans := tracetest.NewSpanRecorder()
	tel.TracerProvider().(*sdktrace.TracerProvider).RegisterSpanProcessor(spans)
	product := chi.NewRouter()
	product.Use(telemetry.Route)
	product.Get("/api/v1/info", http.NotFound)
	dir, generated := site(t)
	h := Router(dir, generated, nil, testRoutes(), Surfaces{
		Product: product, Operator: testRoutes("/operator/v1/runtime"), Telemetry: tel.HTTP(),
		Identity: people{tokens: map[string]idapi.Principal{"viewer": who(idapi.PlansView)}},
	})
	type point struct {
		route  string
		status int
	}
	wantPoints := map[point]uint64{}
	for i, tc := range []struct {
		path, route, token string
		status             int
	}{
		{"/api/v1/info", "/api/v1/*", "", 401},
		{"/operator/v1/runtime", "/operator/v1/*", "", 401},
		{"/api/v1/no/such/thing", "/api/v1/*", "viewer", 404},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "localhost"
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		got := spans.Ended()
		if w.Code != tc.status || len(got) != i+1 {
			t.Fatalf("%s: status %d, spans %d", tc.path, w.Code, len(got))
		}
		span := got[i]
		if span.Name() != "GET "+tc.route || !slices.Contains(span.Attributes(), semconv.HTTPRoute(tc.route)) {
			t.Fatalf("%s span %q attributes %v", tc.path, span.Name(), span.Attributes())
		}
		t.Logf("GET %s returned %d, span %q, http.route=%q", tc.path, w.Code, span.Name(), tc.route)
		wantPoints[point{tc.route, tc.status}]++
	}
	ctx, cancel := context.WithTimeout(t.Context(), telemetry.ShutdownTimeout)
	defer cancel()
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	var batch metricspb.ExportMetricsServiceRequest
	select {
	case b := <-exports:
		if err := proto.Unmarshal(b, &batch); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no HTTP metrics exported")
	}
	for _, resource := range batch.GetResourceMetrics() {
		for _, scope := range resource.GetScopeMetrics() {
			for _, m := range scope.GetMetrics() {
				if m.GetHistogram() == nil {
					t.Fatalf("unexamined HTTP metric %q", m.GetName())
				}
				for _, dp := range m.GetHistogram().GetDataPoints() {
					var p point
					for _, a := range dp.GetAttributes() {
						value := a.GetValue().GetStringValue()
						if strings.Contains(value, "/info") || strings.Contains(value, "/runtime") || strings.Contains(value, "such") {
							t.Errorf("raw path in %s attribute %v", m.GetName(), a)
						}
						switch a.GetKey() {
						case "http.route":
							p.route = value
						case "http.response.status_code":
							p.status = int(a.GetValue().GetIntValue())
						}
					}
					if m.GetName() == "http.server.request.duration" {
						if wantPoints[p] != dp.GetCount() || dp.GetCount() == 0 {
							t.Errorf("unexpected duration point %+v, count %d", p, dp.GetCount())
						}
						t.Logf("%s http.route=%q status=%d count=%d", m.GetName(), p.route, p.status, dp.GetCount())
						delete(wantPoints, p)
					}
				}
			}
		}
	}
	if len(wantPoints) != 0 {
		t.Fatalf("missing duration points: %v", wantPoints)
	}
}
