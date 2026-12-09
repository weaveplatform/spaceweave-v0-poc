package acceptance

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/pkg/containertest"
)

func collectorSaw(t *testing.T, c containertest.CollectorEndpoint, want ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var logs string
	for {
		current, err := c.Logs(ctx)
		if err != nil {
			t.Fatalf("read Collector log: %v\n%s", err, logs)
		}
		logs = current
		all := true
		for _, s := range want {
			if !strings.Contains(logs, s) {
				all = false
				break
			}
		}
		if all {
			return logs
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Collector did not log %q:\n%s", want, logs)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestAccServeExportsRuntimeMetrics(t *testing.T) {
	c := containertest.Collector(t, filepath.Join(repoRoot, "otel-collector.yaml"))
	s := newAutoSite(t)
	s.env = append(s.env, "SPACEWEAVE_TELEMETRY_ENDPOINT="+c.URL)
	interruptTelemetryServer(t, startServe(t, s), 8*time.Second)

	want := []string{
		"-> Name: go.memory.used",
		"-> Name: go.memory.gc.cycles",
		"-> Name: go.goroutine.count",
		"-> Name: go.processor.limit",
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		want = append(want, "-> Name: process.cpu.time")
	}
	if runtime.GOOS == "linux" {
		want = append(want, "-> Name: process.memory.usage")
	}
	collectorSaw(t, c, want...)
}

func TestAccServeFlushesTelemetryOnShutdown(t *testing.T) {
	c := containertest.Collector(t, filepath.Join(repoRoot, "otel-collector.yaml"))
	s := newAutoSite(t)
	// Delay the periodic export so the Collector sees the reading only if shutdown flushes it.
	s.env = append(s.env, "SPACEWEAVE_TELEMETRY_ENDPOINT="+c.URL, "OTEL_METRIC_EXPORT_INTERVAL=3600000")
	interruptTelemetryServer(t, startServe(t, s), 5*time.Second)

	logs := collectorSaw(t, c,
		"-> Name: go.memory.used",
		"-> service.name: Str(spaceweave)",
		"-> service.version: Str(devel)",
	)
	t.Logf("Collector output after shutdown:\n%s", logs)
}

func interruptTelemetryServer(t *testing.T, run *serveProcess, timeout time.Duration) {
	t.Helper()
	start := time.Now()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	if err := run.srv.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-run.exited:
		run.stopped = true
		if err != nil {
			t.Fatalf("server exit: %v\n%s", err, &run.log)
		}
		t.Logf("server exited 0 after %s", time.Since(start))
	case <-deadline.C:
		t.Fatalf("server still running %s after interrupt:\n%s", timeout, &run.log)
	}
}

func TestAccServeExitsWhenCollectorIsDown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	s := newAutoSite(t)
	s.env = append(s.env, "SPACEWEAVE_TELEMETRY_ENDPOINT="+endpoint)
	run := startServe(t, s)
	if err := run.srv.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-run.exited:
		run.stopped = true
		if err != nil {
			t.Fatalf("server exit: %v\n%s", err, &run.log)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("server still running 8 s after interrupt:\n%s", &run.log)
	}
	if !strings.Contains(run.log.String(), "telemetry flush failed") {
		t.Fatalf("missing failed flush warning:\n%s", &run.log)
	}
}

// metricHasRoute resets at each exported metric or span so a route on a
// different instrument, or on a trace, cannot satisfy the metric check.
func metricHasRoute(log, metric, route string) bool {
	matching := false
	for line := range strings.Lines(log) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Metric #"), strings.HasPrefix(line, "Span #"):
			matching = false
		case line == "-> Name: "+metric:
			matching = true
		case matching && line == "-> http.route: Str("+route+")":
			return true
		}
	}
	return false
}

func TestAccServeExportsHTTPTelemetry(t *testing.T) {
	c := containertest.Collector(t, filepath.Join(repoRoot, "otel-collector.yaml"))
	s := newAutoSite(t)
	s.env = append(s.env, "SPACEWEAVE_TELEMETRY_ENDPOINT="+c.URL)
	run := startServe(t, s)
	token := claim(t, run.base)
	for path, want := range map[string]int{
		"/api/v1/floorplans/no-such-plan": http.StatusNotFound,
		"/operator/v1/runtime":            http.StatusOK,
	} {
		r := send(t, run.base, call{method: http.MethodGet, path: path, token: token})
		if r.status != want {
			t.Fatalf("GET %s: %s", path, r)
		}
		t.Logf("GET %s returned %d", path, r.status)
	}
	stream, res, err := openResourceStream(t.Context(), run.base, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.close)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("stream status %d", res.StatusCode)
	}
	for _, want := range []string{"retry: 3000", "event: reading\n"} {
		event, err := stream.event()
		if err != nil || !strings.HasPrefix(event, want) {
			t.Fatalf("event %q, want %q: %v", event, want, err)
		}
		t.Log(event)
	}
	stream.close()
	if err := run.srv.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-run.exited:
		run.stopped = true
		if err != nil {
			t.Fatalf("serve exit: %v\n%s", err, &run.log)
		}
		t.Log("serve exited 0 after interrupt")
	case <-time.After(8 * time.Second):
		t.Fatalf("serve still running after interrupt:\n%s", &run.log)
	}

	const metric = "http.server.request.duration"
	collectorSaw(t, c, "-> Name: "+metric, "GET /api/v1/floorplans/{id}\n", "GET /operator/v1/runtime\n")
	log, err := c.Logs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/v1/floorplans/{id}", "/operator/v1/runtime"} {
		if !metricHasRoute(log, metric, route) {
			t.Fatalf("missing %s with route %s:\n%s", metric, route, log)
		}
		name := regexp.MustCompile("(?m)Name +: GET " + regexp.QuoteMeta(route) + "$")
		if !name.MatchString(log) {
			t.Fatalf("missing span GET %s:\n%s", route, log)
		}
		t.Logf("Collector exported span %q and %s with http.route=%q", "GET "+route, metric, route)
	}
}
