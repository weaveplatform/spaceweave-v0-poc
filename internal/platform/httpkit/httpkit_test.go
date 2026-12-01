package httpkit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUnitProblemHandlers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request, error)
		err     error
		want    int
		detail  string
	}{
		{"explicit", ResponseError, &Error{Status: 409, Slug: "state-conflict", Detail: "Changed state"}, 409, "Changed state"},
		{"internal", ResponseError, errors.New("/private/secret token"), 500, "The request could not be completed."},
		{"invalid", RequestError, errors.New("bad binding"), 400, "The request does not match the API contract."},
		{"large", RequestError, &http.MaxBytesError{Limit: 4}, 413, "The request exceeds the upload limit."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.handler(w, httptest.NewRequest(http.MethodGet, "/", nil), tc.err)
			var p Problem
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.want || p.Detail != tc.detail ||
				w.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("%d %+v", w.Code, p)
			}
		})
	}
	if got := (&Error{Detail: "public error"}).Error(); got != "public error" {
		t.Fatal(got)
	}
}
