package resources

import (
	"runtime"
	"runtime/debug"
	"testing"
	"testing/fstest"
	"time"
)

func linuxFiles(memoryMax string, withStat bool) fstest.MapFS {
	files := fstest.MapFS{
		statusPath:        {Data: []byte("Name:\tspaceweave\nVmPeak:\t  200000 kB\nVmRSS:\t  154624 kB\nThreads:\t12\n")},
		memoryCurrentPath: {Data: []byte("200000000\n")},
		memoryMaxPath:     {Data: []byte(memoryMax + "\n")},
	}
	if withStat {
		files[memoryStatPath] = &fstest.MapFile{Data: []byte("anon 100000000\nfile 90000000\ninactive_file 41943040\nactive_file 1000\n")}
	}
	return files
}

func TestUnitSourceReadsLinuxFiles(t *testing.T) {
	tests := []struct {
		name      string
		files     fstest.MapFS
		wantUsed  int64
		wantLimit *int64
	}{
		{"capped", linuxFiles("536870912", true), 158056960, ptr(int64(536870912))},
		{"uncapped", linuxFiles("max", true), 158056960, nil},
		{"no_stat", linuxFiles("max", false), 200000000, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
			r := NewSource(tt.files).Read(now)
			if !r.At.Equal(now) {
				t.Errorf("At = %v, want %v", r.At, now)
			}
			if r.InUse == nil || *r.InUse != 158334976 {
				t.Errorf("InUse = %v, want 158334976", deref(r.InUse))
			}
			if r.Container == nil {
				t.Fatal("Container = nil")
			}
			if r.Container.Used != tt.wantUsed {
				t.Errorf("Container.Used = %d, want %d", r.Container.Used, tt.wantUsed)
			}
			switch {
			case tt.wantLimit == nil && r.Container.Limit != nil:
				t.Errorf("Container.Limit = %d, want nil", *r.Container.Limit)
			case tt.wantLimit != nil && (r.Container.Limit == nil || *r.Container.Limit != *tt.wantLimit):
				t.Errorf("Container.Limit = %v, want %d", deref(r.Container.Limit), *tt.wantLimit)
			}
		})
	}
}

func TestUnitSourceWithoutLinuxFiles(t *testing.T) {
	// One clean-up guarantees a run to count. Its pause may read as 0 where the
	// system clock is coarse (Windows CI does), so only a negative pause fails.
	runtime.GC()
	r := NewSource(fstest.MapFS{}).Read(time.Now())
	if r.CleanupRuns <= 0 || r.LastPause < 0 {
		t.Errorf("CleanupRuns = %d, LastPause = %v after a clean-up; want runs > 0 and pause >= 0", r.CleanupRuns, r.LastPause)
	}
	if r.InUse != nil {
		t.Errorf("InUse = %d, want nil", *r.InUse)
	}
	if r.Container != nil {
		t.Errorf("Container = %+v, want nil", *r.Container)
	}
	if r.FromSystem <= 0 || r.ForData <= 0 || r.Cores <= 0 || r.Tasks <= 0 {
		t.Errorf("FromSystem = %d, ForData = %d, Cores = %d, Tasks = %d; want all > 0",
			r.FromSystem, r.ForData, r.Cores, r.Tasks)
	}
}

// A file the kernel would never write must not produce a wrong figure: the
// field is left out, or the part that cannot be read is ignored.
func TestUnitSourceIgnoresMalformedFiles(t *testing.T) {
	tests := []struct {
		name          string
		files         fstest.MapFS
		wantInUse     bool
		wantContainer *Container
	}{
		{
			name:  "status without VmRSS",
			files: fstest.MapFS{statusPath: {Data: []byte("Name:\tspaceweave\n")}},
		},
		{
			name:  "VmRSS not a number",
			files: fstest.MapFS{statusPath: {Data: []byte("VmRSS:\t lots kB\n")}},
		},
		{
			name:  "memory.current not a number",
			files: fstest.MapFS{memoryCurrentPath: {Data: []byte("lots\n")}},
		},
		{
			name: "inactive_file not a number",
			files: fstest.MapFS{
				memoryCurrentPath: {Data: []byte("1000\n")},
				memoryStatPath:    {Data: []byte("inactive_file lots\n")},
			},
			wantContainer: &Container{Used: 1000},
		},
		{
			name: "inactive_file above memory.current",
			files: fstest.MapFS{
				memoryCurrentPath: {Data: []byte("1000\n")},
				memoryStatPath:    {Data: []byte("inactive_file 2000\n")},
			},
			wantContainer: &Container{Used: 1000},
		},
		{
			name: "memory.stat without inactive_file",
			files: fstest.MapFS{
				memoryCurrentPath: {Data: []byte("1000\n")},
				memoryStatPath:    {Data: []byte("anon 10\n")},
			},
			wantContainer: &Container{Used: 1000},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewSource(tt.files).Read(time.Now())
			if r.InUse != nil {
				t.Errorf("InUse = %d, want nil", *r.InUse)
			}
			switch {
			case tt.wantContainer == nil && r.Container != nil:
				t.Errorf("Container = %+v, want nil", *r.Container)
			case tt.wantContainer != nil && (r.Container == nil || r.Container.Used != tt.wantContainer.Used || r.Container.Limit != nil):
				t.Errorf("Container = %+v, want %+v", r.Container, *tt.wantContainer)
			}
		})
	}
}

func TestUnitSourceCPUPercent(t *testing.T) {
	// Getrusage exists on every unix system and not on Windows.
	wantCPU := runtime.GOOS != "windows"
	s := NewSource(fstest.MapFS{})

	start := time.Now()
	if first := s.Read(start); first.CPUPercent != nil {
		t.Fatalf("first CPUPercent = %v, want nil", *first.CPUPercent)
	}
	spin := 0
	for time.Since(start) < 50*time.Millisecond {
		spin++
	}
	second := s.Read(start.Add(time.Since(start)))

	if !wantCPU {
		if second.CPUPercent != nil {
			t.Fatalf("CPUPercent = %v, want nil on %s", *second.CPUPercent, runtime.GOOS)
		}
		return
	}
	limit := 100 * float64(runtime.NumCPU())
	if second.CPUPercent == nil || *second.CPUPercent <= 0 || *second.CPUPercent > limit {
		t.Fatalf("CPUPercent = %v after %d spins, want in (0, %v]", deref(second.CPUPercent), spin, limit)
	}

	// No wall time since the previous reading gives no percentage rather
	// than a division by zero.
	if again := s.Read(second.At); again.CPUPercent != nil {
		t.Fatalf("CPUPercent with no wall time = %v, want nil", *again.CPUPercent)
	}
}

func TestUnitSourceReleasedAndCPUTime(t *testing.T) {
	debug.FreeOSMemory()
	s := NewSource(fstest.MapFS{})
	first := s.Read(time.Now())
	if first.Released <= 0 || first.Released > first.FromSystem {
		t.Errorf("Released = %d, want in (0, %d] after FreeOSMemory", first.Released, first.FromSystem)
	}
	for start := time.Now(); time.Since(start) < 50*time.Millisecond; {
		// Use CPU between the two readings.
	}
	second := s.Read(time.Now())
	if runtime.GOOS == "windows" {
		if first.CPUTime != nil || second.CPUTime != nil {
			t.Fatalf("CPUTime = %v then %v, want nil on Windows", first.CPUTime, second.CPUTime)
		}
		return
	}
	if first.CPUTime == nil || second.CPUTime == nil {
		t.Fatalf("CPUTime = %v then %v, want two readings on %s", first.CPUTime, second.CPUTime, runtime.GOOS)
	}
	if before, after := first.CPUTime.User+first.CPUTime.System, second.CPUTime.User+second.CPUTime.System; after < before {
		t.Errorf("CPU time decreased from %s to %s", before, after)
	}
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
