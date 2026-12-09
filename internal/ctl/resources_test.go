package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	opclient "github.com/weaveplatform/spaceweave/pkg/client/operator"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// oneByte hands its reader's bytes over one at a time, so every line
// arrives split across reads.
type oneByte struct{ r io.Reader }

func (o oneByte) Read(p []byte) (int, error) { return o.r.Read(p[:min(1, len(p))]) }

func TestUnitReadEventsSplitsServerSentEvents(t *testing.T) {
	stream := "retry: 5000\n" +
		": keep-alive\n" +
		"\n" +
		"event: reading\nid: 1\ndata: {\"tasks\":1}\n\n" +
		"event: reading\nid: 2\ndata: {\"tasks\":2}\n\n" +
		"event: end\ndata: {\"reason\":\"time-limit\"}\n\n"
	var got []string
	err := readEvents(oneByte{strings.NewReader(stream)}, func(event, data string) error {
		got = append(got, event+" "+data)
		return nil
	})
	want := []string{
		`reading {"tasks":1}`,
		`reading {"tasks":2}`,
		`end {"reason":"time-limit"}`,
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}

	stop := errors.New("stop")
	calls := 0
	err = readEvents(strings.NewReader(stream), func(string, string) error { calls++; return stop })
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("calls %d, %v: the callback's error should stop the read", calls, err)
	}
}

func ptr[T any](v T) *T { return &v }

// reading is a reading with the five formats' common figures: 38 MB for
// data, 7.4% of 10 cores, 41 tasks and 212 clean-ups.
func reading() opclient.RuntimeReading {
	var r opclient.RuntimeReading
	r.At = time.Date(2026, 12, 9, 12, 0, 1, 0, time.UTC)
	r.Memory.ForData = 38 * mebibyte
	r.Memory.FromSystem = 58 * mebibyte
	r.Cpu.Cores = 10
	r.Cpu.Percent = ptr(float32(7.4))
	r.Tasks = 41
	r.Cleanup.Runs = 212
	r.Cleanup.LastPauseMs = 0.3
	return r
}

func withContainer(r *opclient.RuntimeReading, limit *int64) {
	r.Container = &struct {
		MemoryLimit *int64 `json:"memoryLimit"`
		MemoryUsed  int64  `json:"memoryUsed"`
	}{MemoryLimit: limit, MemoryUsed: 151 * mebibyte}
}

func TestUnitFormatReading(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*opclient.RuntimeReading)
		want string
	}{
		{"container_with_a_limit", func(r *opclient.RuntimeReading) {
			r.Memory.InUse = ptr(int64(151 * mebibyte))
			withContainer(r, ptr(int64(11950*mebibyte)))
		}, "12:00:01  memory 151 MB in RAM, container 151 of 11,950 MB  data 38 MB  CPU 7.4% of 10 cores  tasks 41  clean-ups 212 (last 0.3 ms)"},
		{"container_without_a_limit", func(r *opclient.RuntimeReading) {
			r.Memory.InUse = ptr(int64(151 * mebibyte))
			withContainer(r, nil)
		}, "12:00:01  memory 151 MB in RAM, container 151 MB, no limit  data 38 MB  CPU 7.4% of 10 cores  tasks 41  clean-ups 212 (last 0.3 ms)"},
		{"from_the_system", func(*opclient.RuntimeReading) {},
			"12:00:01  memory 58 MB from the system  data 38 MB  CPU 7.4% of 10 cores  tasks 41  clean-ups 212 (last 0.3 ms)"},
		{"no_cpu_percent", func(r *opclient.RuntimeReading) { r.Cpu.Percent = nil },
			"12:00:01  memory 58 MB from the system  data 38 MB  CPU – of 10 cores  tasks 41  clean-ups 212 (last 0.3 ms)"},
		{"in_ram_outside_a_container", func(r *opclient.RuntimeReading) {
			r.Memory.InUse = ptr(int64(151 * mebibyte))
		}, "12:00:01  memory 151 MB in RAM  data 38 MB  CPU 7.4% of 10 cores  tasks 41  clean-ups 212 (last 0.3 ms)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := reading()
			tc.edit(&r)
			got := formatReading(r, time.UTC)
			if got != tc.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tc.want)
			}
			for _, word := range []string{"RSS", "GC", "goroutine"} {
				if strings.Contains(got, word) {
					t.Fatalf("%q uses the abbreviation %q", got, word)
				}
			}
		})
	}
}

// script is what one connection to the fake stream sends: readings, each
// followed by its pause, then an end event unless reason is empty.
type script struct {
	readings []time.Duration
	reason   string
}

// streamServer serves the scripts in turn, one per connection, and
// counts the connections.
func streamServer(t *testing.T, scripts ...script) (string, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	router := chi.NewRouter()
	router.Get(sdk.OperatorPrefix+"/runtime/resources", func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1)) - 1
		if n >= len(scripts) {
			t.Errorf("connection %d has no script", n+1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher) //nolint:forcetypeassert // httptest's writer flushes
		_, _ = io.WriteString(w, "retry: 1000\n\n")
		for i, pause := range scripts[n].readings {
			data, _ := json.Marshal(reading())
			_, _ = fmt.Fprintf(w, "event: reading\nid: %d\ndata: %s\n\n", i, data)
			flusher.Flush()
			select {
			case <-time.After(pause):
			case <-r.Context().Done():
				return
			}
		}
		if scripts[n].reason != "" {
			_, _ = fmt.Fprintf(w, "event: end\ndata: {\"reason\":%q}\n\n", scripts[n].reason)
		}
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server.URL, calls
}

func runResources(ctx context.Context, endpoint string, args ...string) (string, error) {
	var stdout bytes.Buffer
	root := New(App{
		Stdout: &stdout, Stderr: io.Discard,
		Getenv: func(k string) (string, bool) {
			v, ok := map[string]string{
				"SPACEWEAVECTL_TOKEN": "swp_test", "SPACEWEAVECTL_ENDPOINT": endpoint,
			}[k]
			return v, ok
		},
	})
	root.SetArgs(append([]string{"operator", "resources"}, args...))
	err := root.ExecuteContext(ctx)
	return stdout.String(), err
}

func lines(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }

func TestUnitOperatorResourcesCommand(t *testing.T) {
	t.Run("count", func(t *testing.T) {
		endpoint, calls := streamServer(t,
			script{readings: []time.Duration{0, 0}, reason: "time-limit"},
			script{readings: []time.Duration{0, 0, 0}, reason: "time-limit"})
		out, err := runResources(t.Context(), endpoint, "--count", "3")
		if err != nil || len(lines(out)) != 3 || calls.Load() != 2 {
			t.Fatalf("%d connections, %v:\n%s", calls.Load(), err, out)
		}
		if !strings.HasSuffix(lines(out)[0], "  tasks 41  clean-ups 212 (last 0.3 ms)") {
			t.Fatalf("not a formatted reading: %s", lines(out)[0])
		}
	})
	t.Run("json", func(t *testing.T) {
		endpoint, _ := streamServer(t, script{readings: []time.Duration{0, 0}, reason: "shutdown"})
		out, err := runResources(t.Context(), endpoint, "--json")
		if err != nil || len(lines(out)) != 2 {
			t.Fatalf("%v:\n%s", err, out)
		}
		for _, line := range lines(out) {
			var r opclient.RuntimeReading
			if err := json.Unmarshal([]byte(line), &r); err != nil || r.Tasks != 41 {
				t.Fatalf("%q: %v", line, err)
			}
		}
	})
	t.Run("reconnect", func(t *testing.T) {
		endpoint, calls := streamServer(t,
			script{readings: []time.Duration{0}, reason: "time-limit"},
			script{readings: []time.Duration{0}, reason: "shutdown"})
		out, err := runResources(t.Context(), endpoint)
		if err != nil || len(lines(out)) != 2 || calls.Load() != 2 {
			t.Fatalf("%d connections, %v:\n%s", calls.Load(), err, out)
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		endpoint, calls := streamServer(t, script{readings: []time.Duration{0}, reason: "shutdown"})
		out, err := runResources(t.Context(), endpoint)
		if err != nil || len(lines(out)) != 1 || calls.Load() != 1 {
			t.Fatalf("%d connections, %v:\n%s", calls.Load(), err, out)
		}
	})
	t.Run("refused", func(t *testing.T) {
		router := chi.NewRouter()
		router.Get(sdk.OperatorPrefix+"/runtime/resources", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"type":"about:blank","title":"forbidden","status":403}`)
		})
		server := httptest.NewServer(router)
		defer server.Close()
		_, err := runResources(t.Context(), server.URL)
		if !errors.Is(err, sdk.ErrForbidden) || !strings.Contains(err.Error(), "forbidden") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		_, err := runResources(t.Context(), server.URL, "--count", "1")
		if err == nil || !strings.Contains(err.Error(), "read resources") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no_timeout", func(t *testing.T) {
		before := sdk.DefaultTimeouts[sdk.CostStandard]
		sdk.DefaultTimeouts[sdk.CostStandard] = 50 * time.Millisecond
		t.Cleanup(func() { sdk.DefaultTimeouts[sdk.CostStandard] = before })
		endpoint, _ := streamServer(t, script{readings: []time.Duration{100 * time.Millisecond, 0}, reason: "shutdown"})
		out, err := runResources(t.Context(), endpoint)
		if err != nil || len(lines(out)) != 2 {
			t.Fatalf("%v:\n%s", err, out)
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		endpoint, calls := streamServer(t, script{readings: []time.Duration{time.Minute}})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := runResources(ctx, endpoint)
			done <- err
		}()
		// Ctrl+C comes once the stream is open, while the command waits
		// for a reading the server holds back for a minute.
		for calls.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Ctrl+C should exit cleanly: %v", err)
		}
	})
	t.Run("broken", func(t *testing.T) {
		endpoint, _ := streamServer(t, script{readings: []time.Duration{0}})
		_, err := runResources(t.Context(), endpoint)
		if !errors.Is(err, errNoEnd) || !strings.Contains(err.Error(), "read resources") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		for _, event := range []string{"reading", "end"} {
			router := chi.NewRouter()
			router.Get(sdk.OperatorPrefix+"/runtime/resources", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "event: %s\ndata: {\n\n", event)
			})
			server := httptest.NewServer(router)
			_, err := runResources(t.Context(), server.URL)
			server.Close()
			if err == nil || !strings.Contains(err.Error(), "read resources: "+event) {
				t.Fatalf("%s: got %v", event, err)
			}
		}
	})
	t.Run("negative_count", func(t *testing.T) {
		_, err := runResources(t.Context(), "http://127.0.0.1:1", "--count", "-1")
		if !errors.Is(err, ErrUsage) {
			t.Fatalf("got %v", err)
		}
	})
}
