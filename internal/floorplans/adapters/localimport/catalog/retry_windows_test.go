package catalog

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A reader holding catalog.json open, as the site's poll does, made the
// worker's claim fail outright; now the replacement waits for it.
func TestUnitWriteFileWaitsForAReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = r.Close()
		close(released)
	}()
	if err := WriteFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	<-released
	if got, err := readFile(path); err != nil || string(got) != "new" {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestUnitSharingConflict(t *testing.T) {
	for err, want := range map[error]bool{
		&os.LinkError{Op: "rename", Err: windows.ERROR_ACCESS_DENIED}:   true,
		&os.PathError{Op: "open", Err: windows.ERROR_SHARING_VIOLATION}: true,
		&os.PathError{Op: "open", Err: windows.ERROR_FILE_NOT_FOUND}:    false,
	} {
		if got := sharingConflict(err); got != want {
			t.Errorf("%v: %v", err, got)
		}
	}
}
