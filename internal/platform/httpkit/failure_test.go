package httpkit

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func TestUnitFailureAnswersEachKind(t *testing.T) {
	many := make([]string, MaxProblems+3)
	for i := range many {
		many[i] = "p"
	}
	words := Words{NotFound: "There is no such place.", Unavailable: "The places are temporarily unavailable."}
	for _, tc := range []struct {
		err          error
		status       int
		slug, detail string
	}{
		{&kernel.Invalid{Problems: many}, 422, "invalid-input", "and 3 more"},
		{fmt.Errorf("save: %w", &kernel.Conflict{Detail: "the site has buildings"}), 409, "state-conflict", "The site has buildings."},
		{kernel.Mark(kernel.ErrStale, "places: stale"), 409, "state-conflict", "Reload it"},
		{kernel.Mark(kernel.ErrNotFound, "places: gone"), 404, "not-found", "There is no such place."},
		{kernel.ErrUnauthenticated, 401, "unauthorized", "Sign in"},
		{fmt.Errorf("%w: needs x", kernel.ErrForbidden), 403, "forbidden", "permission"},
		{errors.New("/secret/path: broken"), 503, "temporarily-unavailable", "The places are"},
	} {
		got := Failure(tc.err, words)
		if got.Status != tc.status || got.Slug != tc.slug || !strings.Contains(got.Detail, tc.detail) {
			t.Errorf("%v: %+v", tc.err, got)
		}
	}
	if got := Failure(kernel.ErrNotFound, Words{}); got.Detail != "Resource not found." {
		t.Error(got)
	}
	if got := Failure(errors.New("x"), Words{}); got.Status != http.StatusServiceUnavailable || got.Detail == "" {
		t.Error(got)
	}
	if got := Failure(&kernel.Conflict{}, Words{}); got.Detail != "" {
		t.Error(got)
	}
	if got := Failure(&kernel.Conflict{Detail: "done."}, Words{}); got.Detail != "Done." {
		t.Error(got)
	}
}
