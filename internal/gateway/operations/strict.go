package operations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// maxBody is far beyond any operator JSON body: a brand of 20 themes of 14
// tokens, or a site.
const maxBody = 256 << 10

type bodyKey struct{}

var errTrailing = errors.New("unexpected data after the body")

// strictJSON keeps each JSON request body for its handler to decode with
// decodeStrict. The generated body types drop fields they don't know, so a
// misspelt field would otherwise be silently ignored; the handlers decode
// the kept body into their own types and refuse unknown fields instead.
func strictJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			next.ServeHTTP(w, r)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			httpkit.RequestError(w, r, err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), bodyKey{}, data)))
	})
}

// decodeStrict decodes the request body into v, refusing unknown fields
// and anything after the value.
func decodeStrict(ctx context.Context, v any) error {
	data, _ := ctx.Value(bodyKey{}).([]byte)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errTrailing
	}
	if err != nil {
		return &httpkit.Error{
			Status: http.StatusBadRequest, Slug: "invalid-request",
			Detail: "The request does not match the API contract: " + strings.TrimPrefix(err.Error(), "json: "),
		}
	}
	return nil
}
