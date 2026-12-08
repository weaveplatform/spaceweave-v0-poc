// Package ratelimit limits each caller's REST requests by the cost class
// the contracts give each operation: a token bucket per caller per class,
// the expensive one far smaller than the standard one. A spent bucket
// answers 429 with Retry-After and the RateLimit-Policy and RateLimit
// fields of the IETF rate limit headers draft, naming the bucket.
package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/gen/operations"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// Rate is a bucket of Requests that refills completely every Per. No
// Requests means no limit.
type Rate struct {
	Requests int           `yaml:"requests"`
	Per      time.Duration `yaml:"per"`
}

// Limits are the rate of each cost class.
type Limits struct {
	Standard  Rate `yaml:"standard"`
	Expensive Rate `yaml:"expensive"`
}

// Default is generous for people and scripts and keeps one caller from
// queueing more conversions, simulations or deliveries than the server can
// work through.
var Default = Limits{
	Standard:  Rate{Requests: 600, Per: time.Minute},
	Expensive: Rate{Requests: 30, Per: time.Minute},
}

// ErrRate is a rate that can't be read or used.
var ErrRate = errors.New("a rate is <requests>/<duration>, such as 600/1m, with 0 requests for no limit")

// ParseRate reads a rate written as String writes it.
func ParseRate(s string) (Rate, error) {
	n, per, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok {
		return Rate{}, fmt.Errorf("%w: %q", ErrRate, s)
	}
	requests, err := strconv.Atoi(n)
	if err != nil {
		return Rate{}, fmt.Errorf("%w: %q", ErrRate, s)
	}
	d, err := time.ParseDuration(per)
	if err != nil {
		return Rate{}, fmt.Errorf("%w: %q", ErrRate, s)
	}
	r := Rate{Requests: requests, Per: d}
	return r, r.Check()
}

// Check is ErrRate for a rate that can't limit anything.
func (r Rate) Check() error {
	if r.Requests < 0 || r.Requests > 0 && r.Per < time.Second {
		return fmt.Errorf("%w: got %s (at least a second per bucket)", ErrRate, r)
	}
	return nil
}

func (r Rate) String() string { return fmt.Sprintf("%d/%s", r.Requests, r.Per) }

// Check is ErrRate naming the class whose rate is wrong.
func (l Limits) Check() error {
	if err := l.Standard.Check(); err != nil {
		return fmt.Errorf("standard: %w", err)
	}
	if err := l.Expensive.Check(); err != nil {
		return fmt.Errorf("expensive: %w", err)
	}
	return nil
}

type key struct {
	cost operations.Cost
	who  string
}

// bucket is a token bucket kept as the time it will next be full (the
// generic cell rate algorithm): whole durations, so a bucket refills on the
// exact nanosecond and nothing drifts by rounding.
type bucket struct{ full time.Time }

// Limiter keeps the buckets. Its zero value is not usable; use New.
type Limiter struct {
	rates   map[operations.Cost]Rate
	now     func() time.Time
	mu      sync.Mutex
	buckets map[key]*bucket
	swept   time.Time
}

// New limits to l, reading the time from now.
func New(l Limits, now func() time.Time) *Limiter {
	return &Limiter{
		rates:   map[operations.Cost]Rate{operations.Standard: l.Standard, operations.Expensive: l.Expensive},
		now:     now,
		buckets: map[key]*bucket{},
		swept:   now(),
	}
}

// Middleware limits a generated server's operations. It must run where chi
// has routed the request, as a generated server's own middleware, because
// it finds the operation by the pattern chi matched.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cost := operations.Standard
		if rctx := chi.RouteContext(r.Context()); rctx != nil && len(rctx.RoutePatterns) > 0 {
			// Each router a request passes through adds its pattern; the
			// generated server's, last, is the whole path template.
			if op, ok := operations.Find(r.Method, rctx.RoutePatterns[len(rctx.RoutePatterns)-1]); ok {
				cost = op.Cost
			}
		}
		rate := l.rates[cost]
		if rate.Requests <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		if wait, ok := l.take(key{cost: cost, who: caller(r)}, rate); !ok {
			seconds := max(1, int(math.Ceil(wait.Seconds())))
			h := w.Header()
			h.Set("Retry-After", strconv.Itoa(seconds))
			h.Set("RateLimit-Policy", fmt.Sprintf("%q;q=%d;w=%d", cost, rate.Requests, int(rate.Per.Seconds())))
			h.Set("RateLimit", fmt.Sprintf("%q;r=0;t=%d", cost, seconds))
			httpkit.WriteProblem(w, http.StatusTooManyRequests, "rate-limited",
				fmt.Sprintf("Too many %s requests: %d each %s. Try again in %d seconds.", cost, rate.Requests, rate.Per, seconds))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// caller is whose bucket a request draws on: the signed-in person or
// application, else the address it came from.
func caller(r *http.Request) string {
	if p, ok := kernel.PrincipalFrom(r.Context()); ok && p.Kind != kernel.KindAnonymous {
		return p.Actor()
	}
	if ip := kernel.RequestFrom(r.Context()).SourceIP; ip != "" {
		return "ip:" + ip
	}
	return "ip:" + r.RemoteAddr
}

// take spends a token from k's bucket, or says how long until there is one.
func (l *Limiter) take(k key, rate Rate) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	b := l.buckets[k]
	if b == nil {
		b = &bucket{full: now}
		l.buckets[k] = b
	}
	full := b.full
	if full.Before(now) {
		full = now
	}
	full = full.Add(rate.Per / time.Duration(rate.Requests))
	if over := full.Sub(now) - rate.Per; over > 0 {
		return over, false
	}
	b.full = full
	return 0, true
}

// sweep forgets buckets idle long enough to have refilled: a full bucket is
// what a new caller gets anyway, and every address that ever called would
// otherwise be kept for good.
func (l *Limiter) sweep(now time.Time) {
	longest := max(l.rates[operations.Standard].Per, l.rates[operations.Expensive].Per)
	if now.Sub(l.swept) < longest {
		return
	}
	l.swept = now
	for k, b := range l.buckets {
		if !now.Before(b.full) {
			delete(l.buckets, k)
		}
	}
}
