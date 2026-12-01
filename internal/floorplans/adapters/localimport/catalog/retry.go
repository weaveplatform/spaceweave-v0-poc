package catalog

import (
	"os"
	"time"
)

// shareWait bounds how long a read or a replacement of a catalogue file
// waits out another handle on it. The site polls catalog.json every couple
// of seconds and the worker reads it between jobs, so on Windows, where an
// open file can't be replaced or a file being replaced can't be opened, the
// two collide routinely. Without the retry the collision fails a claim and
// the queued plan waits for the next poll, or a request answers 500.
const shareWait = time.Second

// retry runs fn until it succeeds, fails with an error transient doesn't
// accept, or shareWait has passed.
func retry(transient func(error) bool, fn func() error) error {
	deadline := time.Now().Add(shareWait)
	for {
		err := fn()
		if err == nil || !transient(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rename(from, to string) error {
	return retry(sharingConflict, func() error { return os.Rename(from, to) })
}

func readFile(path string) ([]byte, error) {
	var b []byte
	err := retry(sharingConflict, func() error {
		var err error
		b, err = os.ReadFile(path) //nolint:gosec // callers pass the catalogue's own files
		return err                 //nolint:wrapcheck // stays a *PathError; callers check ErrNotExist and wrap it
	})
	return b, err
}
