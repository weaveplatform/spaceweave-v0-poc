package sdk

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

// Retry bounds the attempts of one call and the pauses between them.
//
// Reads (GET and HEAD) are retried after a connection error and on 429,
// 502, 503 and 504; a write only when the contracts mark its operation
// idempotent, with one Idempotency-Key for every attempt. An expensive
// operation is retried only when the server said when, a 429 or 503 with
// Retry-After: its failure is more likely to be load than chance.
//
// Pauses grow exponentially from InitialDelay to MaxDelay with jitter, so
// clients turned away together do not come back together. A Retry-After is
// honoured; one beyond MaxDelay returns the server's response at once
// instead of retrying too early.
type Retry struct {
	MaxAttempts  int
	InitialDelay time.Duration
	MaxDelay     time.Duration
}

// DefaultRetry permits at most three attempts.
var DefaultRetry = Retry{
	MaxAttempts:  3,
	InitialDelay: 100 * time.Millisecond,
	MaxDelay:     2 * time.Second,
}

func (r Retry) do(c *Client, req *http.Request, client *http.Client, op Operation) (*http.Response, error) {
	delay := r.InitialDelay
	for attempt := 1; ; attempt++ {
		if attempt > 1 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, fmt.Errorf("replay request body: %w", err)
			}
			req.Body = body
		}
		resp, err := client.Do(req)
		if attempt >= r.MaxAttempts || req.Context().Err() != nil || !retryable(req, op, resp, err) {
			return resp, err //nolint:wrapcheck // preserve the HTTP response and transport error
		}
		// Half the delay, plus up to as much again at random.
		pause := delay/2 + time.Duration(c.random()*float64(delay/2))
		if resp != nil {
			if value := resp.Header.Get("Retry-After"); value != "" {
				pause = retryAfter(value, pause, c.now())
			}
		}
		if pause > r.MaxDelay {
			return resp, err //nolint:wrapcheck // caller handles the final server response
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err := c.sleep(req.Context(), pause); err != nil {
			return nil, fmt.Errorf("retry interrupted: %w", err)
		}
		delay = min(2*delay, r.MaxDelay)
	}
}

// retryable is whether another attempt may help and cannot harm.
func retryable(req *http.Request, op Operation, resp *http.Response, err error) bool {
	read := req.Method == http.MethodGet || req.Method == http.MethodHead
	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	if !read && (!op.Idempotent || !replayable) {
		return false
	}
	if op.Cost == CostExpensive {
		return err == nil && resp.Header.Get("Retry-After") != "" &&
			(resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable)
	}
	if err != nil {
		return true
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// retryAfter is a Retry-After value, seconds or an HTTP date, as a pause
// from now; fallback when it is neither.
func retryAfter(value string, fallback time.Duration, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		const maxSeconds = int64((1<<63 - 1) / time.Second)
		if seconds > maxSeconds {
			return time.Duration(1<<63 - 1)
		}
		return time.Duration(seconds) * time.Second
	}
	if until, err := http.ParseTime(value); err == nil {
		return max(0, until.Sub(now))
	}
	return fallback
}

// jitter spreads retries; it needs no secrecy.
func jitter() float64 { return rand.Float64() } //nolint:gosec // jitter, not a secret
