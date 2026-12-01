package catalog

import (
	"errors"

	"golang.org/x/sys/windows"
)

// sharingConflict is another handle on the file: a reader holding it open
// while MoveFileEx replaces it (access denied), or a replacement in flight
// while it is opened (sharing violation). A permission that is really
// missing is retried too, but only until shareWait.
func sharingConflict(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
