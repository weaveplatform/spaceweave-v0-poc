package resources

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	every = 5 * time.Millisecond
	// quiet is the one bounded wait these tests use: ten intervals in which
	// a test must show that nothing more happens.
	quiet = 10 * every
)

// fakeRead counts its calls and numbers its readings in Tasks. With a gate,
// each call waits for a token, so a test decides when the next reading is
// taken; closing release lets every waiting call through.
type fakeRead struct {
	calls   atomic.Int64
	gate    chan struct{}
	release chan struct{}
}

func (f *fakeRead) read(now time.Time) Reading {
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-f.release:
		}
	}
	return Reading{At: now, Tasks: int(f.calls.Add(1))}
}

func TestUnitSamplerOnlyWhileSubscribed(t *testing.T) {
	f := &fakeRead{}
	s := NewSampler(f.read, every, time.Now)

	time.Sleep(quiet)
	if n := f.calls.Load(); n != 0 {
		t.Fatalf("read called %d times with no subscriber, want 0", n)
	}

	readings, unsubscribe := s.Subscribe()
	r := <-readings
	if n := f.calls.Load(); n == 0 || r.Tasks == 0 || r.At.IsZero() {
		t.Fatalf("after one reading: calls = %d, reading = %+v", n, r)
	}

	unsubscribe()
	stopped := f.calls.Load()
	unsubscribe() // a second call is harmless
	for range readings {
		// Drain what was buffered; the loop ends because the channel is closed.
	}
	time.Sleep(quiet)
	if n := f.calls.Load(); n != stopped {
		t.Fatalf("read called %d times after unsubscribe, want %d", n, stopped)
	}

	// The sampler starts again for a new subscriber.
	again, unsubscribeAgain := s.Subscribe()
	defer unsubscribeAgain()
	if r := <-again; r.Tasks <= int(stopped) {
		t.Fatalf("reading after restart = %d, want > %d", r.Tasks, stopped)
	}
}

func TestUnitSamplerSameReadingToEach(t *testing.T) {
	f := &fakeRead{gate: make(chan struct{}), release: make(chan struct{})}
	s := NewSampler(f.read, every, time.Now)

	a, unsubscribeA := s.Subscribe()
	b, unsubscribeB := s.Subscribe()
	defer unsubscribeB()
	defer unsubscribeA()
	defer close(f.release) // runs first, so no read is left waiting

	for want := 1; want <= 3; want++ {
		// Both buffers are empty before each token, so neither subscriber
		// can miss the reading it lets through.
		f.gate <- struct{}{}
		ra, rb := <-a, <-b
		if ra.Tasks != want || rb.Tasks != want {
			t.Fatalf("reading %d: a got %d, b got %d", want, ra.Tasks, rb.Tasks)
		}
	}
}

func TestUnitSamplerFansOutWithoutBlocking(t *testing.T) {
	f := &fakeRead{}
	s := NewSampler(f.read, every, time.Now)

	_, unsubscribeIdle := s.Subscribe() // never reads
	defer unsubscribeIdle()
	readings, unsubscribe := s.Subscribe()
	defer unsubscribe()

	last := 0
	for range 3 {
		r := <-readings
		if r.Tasks <= last {
			t.Fatalf("reading %d after %d, want increasing", r.Tasks, last)
		}
		last = r.Tasks
	}
}

// Many subscribers joining and leaving at once must neither race nor leave a
// sampling goroutine behind; run with -race.
func TestUnitSamplerConcurrentSubscribers(t *testing.T) {
	f := &fakeRead{}
	s := NewSampler(f.read, every, time.Now)

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 3 {
				readings, unsubscribe := s.Subscribe()
				<-readings
				unsubscribe()
			}
		})
	}
	wg.Wait()

	stopped := f.calls.Load()
	time.Sleep(quiet)
	if n := f.calls.Load(); n != stopped {
		t.Fatalf("read called %d times after every subscriber left, want %d", n, stopped)
	}
}
