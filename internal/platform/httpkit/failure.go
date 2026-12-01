package httpkit

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// MaxProblems keeps a 422 readable: past it, the rest are counted.
const MaxProblems = 20

// Words are what a surface calls the records behind it, for the details of
// the failures every module shares.
type Words struct {
	// NotFound is the 404's detail, such as "There is no such place."
	NotFound string
	// Stale is the 409's detail when the record changed since it was read.
	Stale string
	// Unavailable is the 503's detail, such as "The places are
	// temporarily unavailable."
	Unavailable string
}

// Failure is err as the problem its kernel kind means, in words; an error
// of no kind is a 503 that says nothing of what went wrong inside.
func Failure(err error, words Words) *Error {
	var invalid *kernel.Invalid
	var conflict *kernel.Conflict
	switch {
	case errors.As(err, &invalid):
		problems := invalid.Problems
		if len(problems) > MaxProblems {
			problems = append(problems[:MaxProblems:MaxProblems], fmt.Sprintf("and %d more", len(invalid.Problems)-MaxProblems))
		}
		return &Error{Status: http.StatusUnprocessableEntity, Slug: "invalid-input", Detail: strings.Join(problems, "; ")}
	case errors.As(err, &conflict):
		return &Error{Status: http.StatusConflict, Slug: "state-conflict", Detail: sentence(conflict.Detail)}
	case errors.Is(err, kernel.ErrStale):
		return &Error{
			Status: http.StatusConflict, Slug: "state-conflict",
			Detail: or(words.Stale, "It has changed since it was read. Reload it and make the change again."),
		}
	case errors.Is(err, kernel.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Slug: "not-found", Detail: or(words.NotFound, "Resource not found.")}
	case errors.Is(err, kernel.ErrUnauthenticated):
		return &Error{Status: http.StatusUnauthorized, Slug: "unauthorized", Detail: "Sign in first."}
	case errors.Is(err, kernel.ErrForbidden):
		return &Error{Status: http.StatusForbidden, Slug: "forbidden", Detail: "You don't have permission to do that."}
	}
	return &Error{
		Status: http.StatusServiceUnavailable, Slug: "temporarily-unavailable",
		Detail: or(words.Unavailable, "The service is temporarily unavailable."),
	}
}

// sentence is s with a capital and a full stop, as a detail reads.
func sentence(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
