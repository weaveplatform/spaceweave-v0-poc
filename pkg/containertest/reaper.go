package containertest

import (
	"context"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// Every package that go test runs at once shares one reaper container (its
// session is the go test process). When one package finishes, the reaper
// begins to stop; a package starting a container in that moment finds it,
// waits for it, sees it "removing", and testcontainers v0.45 reports that
// as permanent instead of starting a new reaper. Starting again a moment
// later finds no reaper and creates one.
const reaperAttempts = 3

// reaperPause is how long a stopping reaper is given to go; a variable so
// tests need not wait it out.
var reaperPause = defaultReaperPause

const defaultReaperPause = time.Second

// reaperStopping reports the failure above, by the message reaper.go wraps
// it in: there is no error value to match.
func reaperStopping(err error) bool {
	return err != nil && strings.Contains(err.Error(), "wait for reaper")
}

// started runs start, and runs it again while the reaper it found was
// stopping. A container from a failed attempt is removed before the next.
func started[C testcontainers.Container](ctx context.Context, start func() (C, error)) (C, error) {
	for attempt := 1; ; attempt++ {
		ctr, err := start()
		if attempt == reaperAttempts || !reaperStopping(err) {
			return ctr, err
		}
		_ = testcontainers.TerminateContainer(ctr)
		select {
		case <-ctx.Done():
			return ctr, err
		case <-time.After(reaperPause):
		}
	}
}
