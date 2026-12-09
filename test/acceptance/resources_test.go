package acceptance

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAccResourceStreamEndsOnShutdown stops the real server with a readings
// stream open: the stream must say why it ended, and the server must not wait
// out its shutdown grace on it.
func TestAccResourceStreamEndsOnShutdown(t *testing.T) {
	run := startServe(t, newAutoSite(t))
	s, res, err := openResourceStream(t.Context(), run.base, claim(t, run.base))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("HTTP %d", res.StatusCode)
	}
	for _, want := range []string{"retry: 3000", "event: reading\n"} {
		if ev, err := s.event(); err != nil || !strings.HasPrefix(ev, want) {
			t.Fatalf("%q, want %q: %v", ev, want, err)
		}
	}

	if err := run.srv.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	run.stopped = true
	interrupted := time.Now()
	var last string
	for {
		ev, err := s.event()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%v after %q\n%s", err, last, &run.log)
		}
		last = ev
	}
	if last != "event: end\ndata: {\"reason\":\"shutdown\"}" {
		t.Fatalf("last event %q", last)
	}
	select {
	case err := <-run.exited:
		if err != nil {
			t.Fatalf("serve exit: %v\n%s", err, &run.log)
		}
	case <-time.After(5*time.Second - time.Since(interrupted)):
		_ = run.srv.Process.Kill()
		<-run.exited
		t.Fatalf("serve didn't exit within 5 s of the interrupt\n%s", &run.log)
	}
}
