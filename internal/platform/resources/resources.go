package resources

import (
	"bufio"
	"bytes"
	"io/fs"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Interval is how often a reading is taken while anyone listens, and
	// StreamLimit is how long one stream may stay open. Both are fixed by
	// owner decision 6 and are not configurable (ruling R3); the live stream
	// uses both.
	Interval    = time.Second
	StreamLimit = 10 * time.Minute
)

// Reading is one look at the server's resources. Pointer fields are nil when
// the figure is not available on this host.
type Reading struct {
	// At is when the reading was taken.
	At time.Time
	// InUse is the bytes of the server's memory in RAM now (Linux only).
	InUse *int64
	// FromSystem is the bytes the server has taken from the system.
	FromSystem int64
	// Released is the bytes the server has handed back to the system.
	Released int64
	// ForData is the bytes holding live data.
	ForData int64
	// Container is the memory of the container the server runs in (Linux
	// with cgroup v2 only).
	Container *Container
	// CleanupRuns is the number of memory clean-ups so far.
	CleanupRuns int64
	// LastPause is the last memory clean-up's pause; 0 before the first.
	LastPause time.Duration
	// CPUPercent is the CPU used since the previous reading as a percentage
	// of one core, so it can exceed 100 on several cores. It is nil on the
	// first reading and where the operating system gives no figure.
	CPUPercent *float64
	// CPUTime is the CPU the process has used so far, by mode. It is nil
	// where the operating system gives no figure.
	CPUTime *CPUTime
	// Cores is the number of cores the server may use.
	Cores int
	// Tasks is the number of pieces of work running at once.
	Tasks int
}

// CPUTime is the cumulative time the process has spent in user and system mode.
type CPUTime struct {
	User, System time.Duration
}

// Container is the memory of the container the server runs in.
type Container struct {
	// Used is the bytes in use without the reclaimable file cache, the
	// figure container tools show.
	Used int64
	// Limit is the container's memory cap; nil when it has none.
	Limit *int64
}

// Paths are relative to the root of the Source's file system, so production
// passes os.DirFS("/") and tests a fstest.MapFS.
const (
	statusPath        = "proc/self/status"
	memoryCurrentPath = "sys/fs/cgroup/memory.current"
	memoryStatPath    = "sys/fs/cgroup/memory.stat"
	memoryMaxPath     = "sys/fs/cgroup/memory.max"
)

// The order must match the metric* indexes below.
var metricNames = []string{
	"/memory/classes/total:bytes",
	"/memory/classes/heap/objects:bytes",
	"/gc/cycles/total:gc-cycles",
	"/sched/goroutines:goroutines",
	"/memory/classes/heap/released:bytes",
}

const (
	metricFromSystem = iota
	metricForData
	metricCleanupRuns
	metricTasks
	metricReleased
)

// Source takes readings. Its methods are safe from many goroutines.
type Source struct {
	files fs.FS

	mu      sync.Mutex
	samples []metrics.Sample
	// gc is reused because debug.ReadGCStats would otherwise allocate a new
	// pause slice on every reading.
	gc debug.GCStats
	// prevAt and prevCPU are the previous reading's wall time and process
	// CPU time, the base for CPUPercent.
	prevAt  time.Time
	prevCPU time.Duration
	hasPrev bool
}

// NewSource returns a Source that reads the operating system's files from
// files, taken as the root "/".
func NewSource(files fs.FS) *Source {
	samples := make([]metrics.Sample, len(metricNames))
	for i, name := range metricNames {
		samples[i].Name = name
	}
	return &Source{files: files, samples: samples}
}

// Read takes one reading, stamped now. CPUPercent is measured against the
// now of the previous call.
func (s *Source) Read(now time.Time) Reading {
	s.mu.Lock()
	defer s.mu.Unlock()

	// runtime/metrics, unlike runtime.ReadMemStats, does not stop the world.
	metrics.Read(s.samples)
	s.gc.PauseQuantiles = nil
	debug.ReadGCStats(&s.gc)

	r := Reading{
		At:          now,
		InUse:       s.inUse(),
		FromSystem:  s.metric(metricFromSystem),
		Released:    s.metric(metricReleased),
		ForData:     s.metric(metricForData),
		Container:   s.container(),
		CleanupRuns: s.metric(metricCleanupRuns),
		Cores:       runtime.GOMAXPROCS(0),
		Tasks:       int(s.metric(metricTasks)), //nolint:gosec // G115: no process runs 2^31 tasks at once
	}
	user, system, ok := processCPU()
	if ok {
		r.CPUTime = &CPUTime{User: user, System: system}
	}
	r.CPUPercent = s.cpuPercent(now, user+system, ok)
	if len(s.gc.Pause) > 0 {
		r.LastPause = s.gc.Pause[0]
	}
	return r
}

func (s *Source) metric(i int) int64 {
	//nolint:gosec // G115: bytes, clean-ups and tasks of one process stay far below 2^63
	return int64(s.samples[i].Value.Uint64())
}

func (s *Source) cpuPercent(now time.Time, cpu time.Duration, ok bool) *float64 {
	if !ok {
		return nil
	}
	prevAt, prevCPU, hasPrev := s.prevAt, s.prevCPU, s.hasPrev
	s.prevAt, s.prevCPU, s.hasPrev = now, cpu, true
	wall := now.Sub(prevAt)
	if !hasPrev || wall <= 0 {
		return nil
	}
	percent := 100 * float64(cpu-prevCPU) / float64(wall)
	return &percent
}

// inUse reads VmRSS, which the kernel reports in kB of 1024 bytes, not 1000.
func (s *Source) inUse() *int64 {
	value, ok := s.field(statusPath, "VmRSS:")
	if !ok {
		return nil
	}
	kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
	if err != nil {
		return nil
	}
	inUse := kb * 1024
	return &inUse
}

// container reads the cgroup v2 memory files. cgroup v1 has none of them, so
// Container is nil there; supporting v1 is not planned.
func (s *Source) container() *Container {
	current, ok := s.readInt(memoryCurrentPath)
	if !ok {
		return nil
	}
	c := &Container{Used: current - s.inactiveFile(current)}
	// memory.max holds "max" when the container is uncapped, which does not
	// parse and so leaves Limit nil.
	if limit, ok := s.readInt(memoryMaxPath); ok {
		c.Limit = &limit
	}
	return c
}

// inactiveFile returns the reclaimable file cache to leave out of the
// container's use, or 0 when memory.stat is missing, unreadable or larger
// than current, so Used never goes negative.
func (s *Source) inactiveFile(current int64) int64 {
	value, ok := s.field(memoryStatPath, "inactive_file ")
	if !ok {
		return 0
	}
	inactive, err := strconv.ParseInt(value, 10, 64)
	if err != nil || inactive > current {
		return 0
	}
	return inactive
}

// field returns the trimmed rest of the first line of path that starts with
// prefix.
func (s *Source) field(path, prefix string) (string, bool) {
	raw, err := fs.ReadFile(s.files, path)
	if err != nil {
		return "", false
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		if value, found := strings.CutPrefix(scanner.Text(), prefix); found {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

func (s *Source) readInt(path string) (int64, bool) {
	raw, err := fs.ReadFile(s.files, path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
