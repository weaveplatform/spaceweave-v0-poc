//go:build !unix

package resources

import "time"

// processCPU reports no figure where Getrusage does not exist (Windows).
// Reading it there would need a new dependency, so both CPU readings stay nil.
func processCPU() (user, system time.Duration, ok bool) {
	return 0, 0, false
}
