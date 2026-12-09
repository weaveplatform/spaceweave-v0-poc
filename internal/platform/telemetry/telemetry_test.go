package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracespb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/weaveplatform/spaceweave/pkg/containertest"
)

func clearOTELEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "OTEL_") {
			t.Setenv(key, "")
		}
	}
}

type received struct {
	path string
	body []byte
}

type receiver struct {
	url      string
	requests chan received
}

func newReceiver(t *testing.T) receiver {
	t.Helper()
	reqs := make(chan received, 8)
	router := chi.NewRouter()
	for _, path := range []string{"/v1/metrics", "/v1/traces"} {
		router.Post(path, func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read %s: %v", r.URL.Path, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reqs <- received{path: r.URL.Path, body: body}
			w.Header().Set("Content-Type", "application/x-protobuf")
			w.WriteHeader(http.StatusOK)
		})
	}
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return receiver{url: server.URL, requests: reqs}
}

// After synchronous shutdown every completed export is in the channel.
func (r receiver) take(t *testing.T, paths ...string) map[string][]byte {
	t.Helper()
	bodies := make(map[string][]byte)
	var got []string
	for len(r.requests) > 0 {
		req := <-r.requests
		bodies[req.path] = req.body
		got = append(got, req.path)
	}
	slices.Sort(got)
	if !slices.Equal(got, paths) {
		t.Fatalf("%s received %v, want %v", r.url, got, paths)
	}
	return bodies
}

func startTest(t *testing.T, endpoint string, log io.Writer) *Telemetry {
	t.Helper()
	tel, err := Start(t.Context(), Options{
		Endpoint: endpoint, Getenv: os.LookupEnv, Service: "spaceweave", Version: "1.2.3",
		Log: slog.New(slog.NewTextHandler(log, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !tel.Enabled() {
		t.Fatal("providers disabled")
	}
	return tel
}

func recordProbe(t *testing.T, tel *Telemetry) {
	t.Helper()
	c, err := tel.MeterProvider().Meter("test").Int64Counter("probe.count")
	if err != nil {
		t.Fatal(err)
	}
	c.Add(t.Context(), 1)
	_, span := tel.TracerProvider().Tracer("test").Start(t.Context(), "probe")
	span.End()
}

func flush(t *testing.T, tel *Telemetry) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), ShutdownTimeout)
	defer cancel()
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestUnitStartOffWithoutEndpoint(t *testing.T) {
	clearOTELEnv(t)
	var log bytes.Buffer
	tel, err := Start(t.Context(), Options{Getenv: func(string) (string, bool) { return "", false }, Log: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if tel.Enabled() {
		t.Fatal("enabled without an endpoint")
	}
	if _, ok := tel.MeterProvider().(metricnoop.MeterProvider); !ok {
		t.Fatalf("meter provider %T", tel.MeterProvider())
	}
	if _, ok := tel.TracerProvider().(tracenoop.TracerProvider); !ok {
		t.Fatalf("tracer provider %T", tel.TracerProvider())
	}
	flush(t, tel)
	if !strings.Contains(log.String(), `msg="telemetry off"`) {
		t.Fatal(log.String())
	}
}

func checkResource(t *testing.T, r *resourcepb.Resource) {
	t.Helper()
	attrs := map[string]string{}
	for _, a := range r.GetAttributes() {
		attrs[a.GetKey()] = a.GetValue().GetStringValue()
	}
	if attrs["service.name"] != "spaceweave" || attrs["service.version"] != "1.2.3" || attrs["deployment.zone"] != "west" {
		t.Fatalf("resource attributes: %v", attrs)
	}
}

func TestUnitStartExportsToEndpoint(t *testing.T) {
	clearOTELEnv(t)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.name=other,service.version=other,deployment.zone=west")
	r := newReceiver(t)
	var log bytes.Buffer
	tel := startTest(t, r.url+"/", &log)
	recordProbe(t, tel)
	otel.Handle(errors.New("test export error"))
	flush(t, tel)
	if !strings.Contains(log.String(), `msg="telemetry export failed" err="test export error"`) {
		t.Fatal(log.String())
	}
	bodies := r.take(t, "/v1/metrics", "/v1/traces")
	var metrics metricspb.ExportMetricsServiceRequest
	if err := proto.Unmarshal(bodies["/v1/metrics"], &metrics); err != nil {
		t.Fatal(err)
	}
	rs := metrics.GetResourceMetrics()
	if len(rs) != 1 {
		t.Fatalf("metric resources %d", len(rs))
	}
	checkResource(t, rs[0].GetResource())
	scopes := rs[0].GetScopeMetrics()
	if len(scopes) != 1 || len(scopes[0].GetMetrics()) != 1 {
		t.Fatalf("metric scopes: %v", scopes)
	}
	m := scopes[0].GetMetrics()[0]
	points := m.GetSum().GetDataPoints()
	if m.GetName() != "probe.count" || len(points) != 1 || points[0].GetAsInt() != 1 {
		t.Fatalf("counter: %v", m)
	}

	var traces tracespb.ExportTraceServiceRequest
	if err := proto.Unmarshal(bodies["/v1/traces"], &traces); err != nil {
		t.Fatal(err)
	}
	rt := traces.GetResourceSpans()
	if len(rt) != 1 {
		t.Fatalf("trace resources %d", len(rt))
	}
	checkResource(t, rt[0].GetResource())
	ss := rt[0].GetScopeSpans()
	if len(ss) != 1 || len(ss[0].GetSpans()) != 1 || ss[0].GetSpans()[0].GetName() != "probe" {
		t.Fatalf("span scopes: %v", ss)
	}
}

func TestUnitStartFromOTLPEnvironment(t *testing.T) {
	clearOTELEnv(t)
	for _, name := range []string{"traces_only", "general", "config_wins", "signal_wins"} {
		t.Run(name, func(t *testing.T) {
			a, b := newReceiver(t), newReceiver(t)
			var endpoint string
			var wantA, wantB []string
			switch name {
			case "traces_only":
				t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", a.url+"/v1/traces")
				wantA = []string{"/v1/traces"}
			case "general":
				t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", a.url)
				wantA = []string{"/v1/metrics", "/v1/traces"}
			case "config_wins":
				endpoint = a.url
				t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", b.url)
				t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", b.url+"/v1/metrics")
				t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", b.url+"/v1/traces")
				wantA = []string{"/v1/metrics", "/v1/traces"}
			case "signal_wins":
				t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", a.url+"/v1/metrics")
				t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", b.url)
				wantA = []string{"/v1/metrics"}
				wantB = []string{"/v1/traces"}
			}
			var log bytes.Buffer
			tel := startTest(t, endpoint, &log)
			recordProbe(t, tel)
			flush(t, tel)
			a.take(t, wantA...)
			b.take(t, wantB...)
			if name == "traces_only" && !strings.Contains(log.String(), "metrics=off traces=OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") {
				t.Fatal(log.String())
			}
		})
	}
}

func TestUnitShutdownGivesUpAtDeadline(t *testing.T) {
	clearOTELEnv(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	tel := startTest(t, endpoint, io.Discard)
	_, span := tel.TracerProvider().Tracer("test").Start(t.Context(), "probe")
	span.End()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = tel.Shutdown(ctx)
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("shutdown returned %v after %s", err, time.Since(start))
	}
}

func TestAccExportToCollector(t *testing.T) {
	clearOTELEnv(t)
	c := containertest.Collector(t, "../../../otel-collector.yaml")
	tel := startTest(t, c.URL, io.Discard)
	recordProbe(t, tel)
	flush(t, tel)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		logs, err := c.Logs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(logs, "-> Name: probe.count") && strings.Contains(logs, "Name           : probe") && strings.Contains(logs, "-> service.name: Str(spaceweave)") {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Collector missing probe metric, span or resource:\n%s", logs)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestUnitStartInvalidEndpoint(t *testing.T) {
	clearOTELEnv(t)
	tel, err := Start(t.Context(), Options{Endpoint: "http://%xx"})
	if err == nil || tel != nil {
		t.Fatalf("invalid endpoint: telemetry %v, error %v", tel, err)
	}
}
