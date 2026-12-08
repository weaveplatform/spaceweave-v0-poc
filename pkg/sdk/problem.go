package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Errors a *Problem matches with errors.Is, by its status.
var (
	ErrInvalid      = errors.New("invalid request")       // 400 and 422
	ErrUnauthorized = errors.New("authentication needed") // 401
	ErrForbidden    = errors.New("forbidden")             // 403
	ErrNotFound     = errors.New("not found")             // 404
	ErrConflict     = errors.New("conflict")              // 409
	ErrRateLimited  = errors.New("rate limited")          // 429
)

// Problem is an RFC 9457 response, from Check. Status always reflects the
// HTTP response, including non-Problem fallbacks.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
	// Bucket and RetryAfter describe a 429: the cost class whose allowance
	// is spent (standard or expensive), from the RateLimit-Policy header,
	// and how long until it holds a request again.
	Bucket     string        `json:"-"`
	RetryAfter time.Duration `json:"-"`
}

func (p *Problem) Error() string {
	if p.Detail != "" {
		return fmt.Sprintf("Spaceweave HTTP %d: %s: %s", p.Status, p.Title, p.Detail)
	}
	return fmt.Sprintf("Spaceweave HTTP %d: %s", p.Status, p.Title)
}

// Is matches the sentinel for p's status.
func (p *Problem) Is(target error) bool {
	switch target {
	case ErrInvalid:
		return p.Status == http.StatusBadRequest || p.Status == http.StatusUnprocessableEntity
	case ErrUnauthorized:
		return p.Status == http.StatusUnauthorized
	case ErrForbidden:
		return p.Status == http.StatusForbidden
	case ErrNotFound:
		return p.Status == http.StatusNotFound
	case ErrConflict:
		return p.Status == http.StatusConflict
	case ErrRateLimited:
		return p.Status == http.StatusTooManyRequests
	}
	return false
}

// ErrNoResponse is a call with no HTTP response, or a 2xx one without the
// body the contract describes.
var ErrNoResponse = errors.New("no response the contract describes")

// Check is nil for a 2xx response, else a *Problem read from body: pass a
// generated response's HTTPResponse and Body.
func Check(resp *http.Response, body []byte) error {
	if resp == nil {
		return ErrNoResponse
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var problem Problem
	_ = json.Unmarshal(body, &problem)
	problem.Status = resp.StatusCode
	if problem.Type == "" {
		problem.Type = "about:blank"
	}
	if problem.Title == "" {
		problem.Title = http.StatusText(resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		problem.Bucket = bucket(resp.Header.Get("RateLimit-Policy"))
		if v := resp.Header.Get("Retry-After"); v != "" {
			problem.RetryAfter = retryAfter(v, 0, time.Now())
		}
	}
	return &problem
}

// Stream is resp when it succeeded, for the caller to read and close: for
// a raw generated call, such as a download, whose body should not be read
// into memory. Otherwise it reads and closes the body and returns the
// transport error or the *Problem.
func Stream(resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		return nil, fmt.Errorf("Spaceweave request: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close() //nolint:errcheck // the Problem is read below
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return nil, Check(resp, body)
}

// bucket is the first name of a structured-field list such as
// "expensive";q=30;w=60.
func bucket(field string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(field), ";")
	name, _, _ = strings.Cut(name, ",")
	return strings.Trim(strings.TrimSpace(name), `"`)
}
