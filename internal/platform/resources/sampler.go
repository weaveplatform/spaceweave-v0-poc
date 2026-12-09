package resources

import (
	"sync"
	"time"
)

// Sampler takes a reading every interval while at least one subscriber is
// listening, and hands each reading to every subscriber. It needs no Run or
// Close: the first subscriber starts it and the last one to leave stops it.
// Its methods are safe from many goroutines.
type Sampler struct {
	read  func(time.Time) Reading
	every time.Duration
	clock func() time.Time

	mu          sync.Mutex
	subscribers map[chan Reading]struct{}
	// stop and done belong to the running goroutine; both are nil while no
	// one listens.
	stop chan struct{}
	done chan struct{}
}

// NewSampler returns a Sampler that calls read(clock()) every interval while
// anyone listens. Production uses
// NewSampler(NewSource(os.DirFS("/")).Read, Interval, time.Now).
func NewSampler(read func(time.Time) Reading, every time.Duration, clock func() time.Time) *Sampler {
	return &Sampler{
		read:        read,
		every:       every,
		clock:       clock,
		subscribers: map[chan Reading]struct{}{},
	}
}

// Subscribe returns a channel of readings and a function that unsubscribes.
// The channel holds one reading; a subscriber that has not taken it misses the
// next one, so a slow subscriber never holds up the others. Unsubscribing
// closes the channel and may be called more than once. When it removes the
// last subscriber, it returns only after sampling has stopped.
func (s *Sampler) Subscribe() (<-chan Reading, func()) {
	ch := make(chan Reading, 1)

	s.mu.Lock()
	s.subscribers[ch] = struct{}{}
	if s.stop == nil {
		s.stop, s.done = make(chan struct{}), make(chan struct{})
		go s.run(s.stop, s.done)
	}
	s.mu.Unlock()

	var once sync.Once
	return ch, func() { once.Do(func() { s.unsubscribe(ch) }) }
}

func (s *Sampler) unsubscribe(ch chan Reading) {
	s.mu.Lock()
	delete(s.subscribers, ch)
	close(ch)
	if len(s.subscribers) > 0 {
		s.mu.Unlock()
		return
	}
	stop, done := s.stop, s.done
	s.stop, s.done = nil, nil
	close(stop)
	// The goroutine takes the lock to send, so wait for it only after
	// releasing the lock, or the two would deadlock.
	s.mu.Unlock()
	<-done
}

func (s *Sampler) run(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(s.every)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		reading := s.read(s.clock())

		s.mu.Lock()
		select {
		case <-stop:
			// The last subscriber left during read, and a new one may have
			// started another goroutine since: these subscribers are not ours.
			s.mu.Unlock()
			return
		default:
		}
		for ch := range s.subscribers {
			select {
			case ch <- reading:
			default:
			}
		}
		s.mu.Unlock()
	}
}
