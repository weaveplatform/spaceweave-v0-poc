//go:build !unix

package resources

import "time"

// processCPU reports no figure where Getrusage does not exist (Windows).
// Reading it there would need a new dependency, so CPUPercent stays nil.
func processCPU() (time.Duration, bool) {
	return 0, false
}
