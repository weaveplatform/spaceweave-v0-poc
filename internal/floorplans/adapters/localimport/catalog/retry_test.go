package catalog

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

var errBusy = errors.New("busy")

func TestUnitRetryOutlastsTransientErrors(t *testing.T) {
	busy := func(err error) bool { return errors.Is(err, errBusy) }
	calls := 0
	if err := retry(busy, func() error {
		calls++
		if calls < 3 {
			return errBusy
		}
		return nil
	}); err != nil || calls != 3 {
		t.Fatalf("err %v after %d calls", err, calls)
	}

	other := errors.New("gone")
	calls = 0
	if err := retry(busy, func() error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
		t.Fatalf("a lasting error was retried: %v after %d calls", err, calls)
	}

	start := time.Now()
	if err := retry(busy, func() error { return errBusy }); !errors.Is(err, errBusy) {
		t.Fatalf("got %v", err)
	}
	if waited := time.Since(start); waited < shareWait {
		t.Fatalf("gave up after %v", waited)
	}
}

func TestUnitReadFileAndRenameKeepOSErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := readFile(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read: %v", err)
	}
	if err := rename(missing, missing+".2"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rename: %v", err)
	}
}
