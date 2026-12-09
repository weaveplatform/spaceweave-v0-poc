//go:build unix

package resources

import (
	"syscall"
	"time"
)

// processCPU returns the CPU time the whole process has used so far, user and
// system separately. It comes from the operating system rather than from
// runtime/metrics because the runtime refreshes its CPU figures only at each
// memory clean-up, so a quiet server would show 0 most of the time.
func processCPU() (user, system time.Duration, ok bool) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, 0, false
	}
	return time.Duration(usage.Utime.Nano()), time.Duration(usage.Stime.Nano()), true
}
