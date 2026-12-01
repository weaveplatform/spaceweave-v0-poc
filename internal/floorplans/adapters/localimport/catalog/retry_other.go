//go:build !windows

package catalog

// sharingConflict is never the case here: a rename replaces a file that is
// open, and an open never sees a rename half done.
func sharingConflict(error) bool { return false }
