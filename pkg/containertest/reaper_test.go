package containertest

import (
	"context"
	"errors"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

var (
	errStopping = errors.New(`reaper: from container "ca7431ac": wait for reaper ca7431ac: unexpected container status "removing"`)
	errOther    = errors.New("pull access denied")
)

// starts returns a start func that fails with each of errs in turn, then succeeds.
func starts(errs ...error) (func() (*testcontainers.DockerContainer, error), *int) {
	calls := 0
	return func() (*testcontainers.DockerContainer, error) {
		calls++
		if calls <= len(errs) {
			return nil, errs[calls-1]
		}
		return &testcontainers.DockerContainer{}, nil
	}, &calls
}

func TestUnitStartedRetriesAStoppingReaper(t *testing.T) {
	reaperPause = 0
	t.Cleanup(func() { reaperPause = defaultReaperPause })
	cases := []struct {
		name  string
		errs  []error
		calls int
		fails error
	}{
		{"first time", nil, 1, nil},
		{"after the reaper went", []error{errStopping, errStopping}, 3, nil},
		{"gives up", []error{errStopping, errStopping, errStopping}, reaperAttempts, errStopping},
		{"other failures are final", []error{errOther}, 1, errOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, calls := starts(tc.errs...)
			ctr, err := started(context.Background(), start)
			if !errors.Is(err, tc.fails) || *calls != tc.calls {
				t.Fatalf("err %v after %d calls, want %v after %d", err, *calls, tc.fails, tc.calls)
			}
			if tc.fails == nil && ctr == nil {
				t.Fatal("no container")
			}
		})
	}
}

func TestUnitStartedStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start, calls := starts(errStopping, errStopping)
	if _, err := started(ctx, start); !errors.Is(err, errStopping) || *calls != 1 {
		t.Fatalf("err %v after %d calls", err, *calls)
	}
}
