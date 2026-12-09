package acceptance

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/pkg/containertest"
)

func collectorSaw(t *testing.T, c containertest.CollectorEndpoint, want ...string) {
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
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Collector did not log %q:\n%s", want, logs)
		case <-time.After(200 * time.Millisecond):
		}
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
