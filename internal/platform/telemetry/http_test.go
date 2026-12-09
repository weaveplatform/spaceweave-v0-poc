package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/attribute"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

const planRoute = "/api/v1/floorplans/{id}"

func httpProviders() (*Telemetry, *sdkmetric.ManualReader, *tracetest.SpanRecorder) {
	reader := sdkmetric.NewManualReader()
	spans := tracetest.NewSpanRecorder()
	return &Telemetry{
		meters:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		tracers: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		enabled: true,
	}, reader, spans
}

func planRouter(tel *Telemetry) http.Handler {
	inner := chi.NewRouter()
	inner.Use(Route)
	inner.Get(planRoute, http.NotFound)
	outer := chi.NewRouter()
	outer.Handle("/api/v1/*", tel.HTTP()(inner))
	return outer
}

func checkHTTPMetrics(t *testing.T, reader *sdkmetric.ManualReader, route, forbidden string) {
	t.Helper()
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	var durationPoints int
	check := func(name string, attrs attribute.Set) {
		for _, a := range attrs.ToSlice() {
			if strings.Contains(a.Value.Emit(), forbidden) {
				t.Errorf("%s contains raw path in %v", name, a)
			}
		}
	}
	for _, scope := range metrics.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch hist := m.Data.(type) {
			case metricdata.Histogram[int64]:
				for _, p := range hist.DataPoints {
					check(m.Name, p.Attributes)
				}
			case metricdata.Histogram[float64]:
				for _, p := range hist.DataPoints {
					check(m.Name, p.Attributes)
					if m.Name == "http.server.request.duration" {
						durationPoints++
						gotRoute, _ := p.Attributes.Value(semconv.HTTPRouteKey)
						status, _ := p.Attributes.Value(semconv.HTTPResponseStatusCodeKey)
						if gotRoute.AsString() != route || status.AsInt64() != http.StatusNotFound || p.Count != 1 {
							t.Errorf("duration point: %v, count %d", p.Attributes.ToSlice(), p.Count)
						}
					}
				}
			default:
				t.Fatalf("unexamined metric %s (%T)", m.Name, hist)
			}
		}
	}
	if durationPoints != 1 {
		t.Fatalf("got %d duration points, want 1", durationPoints)
	}
}

func TestUnitHTTPRecordsRouteTemplate(t *testing.T) {
	clearOTELEnv(t)
	tel, reader, spans := httpProviders()
	const path = "/api/v1/floorplans/plan-123"
	w := httptest.NewRecorder()
	planRouter(tel).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d", w.Code)
	}
	got := spans.Ended()
	if len(got) != 1 {
		t.Fatalf("got %d spans", len(got))
	}
	span := got[0]
	if span.SpanKind() != trace.SpanKindServer || span.Name() != "GET "+planRoute ||
		!slices.Contains(span.Attributes(), semconv.HTTPRoute(planRoute)) ||
		!slices.Contains(span.Attributes(), semconv.URLPath(path)) {
		t.Fatalf("span %q (%s) %v", span.Name(), span.SpanKind(), span.Attributes())
	}
	checkHTTPMetrics(t, reader, planRoute, "plan-123")
}

func TestUnitHTTPUnmatchedPath(t *testing.T) {
	clearOTELEnv(t)
	tel, reader, _ := httpProviders()
	w := httptest.NewRecorder()
	planRouter(tel).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/no/such/thing", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d", w.Code)
	}
	checkHTTPMetrics(t, reader, "/api/v1/*", "such")
}

func TestUnitHTTPOffIsPassThrough(t *testing.T) {
	clearOTELEnv(t)
	tel := &Telemetry{meters: metricnoop.NewMeterProvider(), tracers: tracenoop.NewTracerProvider()}
	var h http.Handler = chi.NewRouter()
	if tel.HTTP()(h) != h {
		t.Fatal("disabled middleware wrapped its handler")
	}
}

func TestUnitHTTPKeepsFlushing(t *testing.T) {
	clearOTELEnv(t)
	tel, _, _ := httpProviders()
	release := make(chan struct{})
	router := chi.NewRouter()
	router.Get("/", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "a"); err != nil {
			t.Errorf("write: %v", err)
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
			return
		}
		<-release
	})
	srv := httptest.NewServer(tel.HTTP()(router))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var chunk [1]byte
	if _, err := io.ReadFull(resp.Body, chunk[:]); err != nil || chunk[0] != 'a' {
		t.Fatalf("first chunk %q: %v", chunk, err)
	}
}

func TestUnitHTTPContinuesCallersTrace(t *testing.T) {
	clearOTELEnv(t)
	tel, _, spans := httpProviders()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/floorplans/plan-123", nil)
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const parentID = "00f067aa0ba902b7"
	req.Header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	planRouter(tel).ServeHTTP(httptest.NewRecorder(), req)
	got := spans.Ended()
	if len(got) != 1 {
		t.Fatalf("got %d spans", len(got))
	}
	if got[0].SpanContext().TraceID().String() != traceID || got[0].Parent().SpanID().String() != parentID || !got[0].Parent().IsRemote() {
		t.Fatalf("server context %v with parent %v", got[0].SpanContext(), got[0].Parent())
	}
}
