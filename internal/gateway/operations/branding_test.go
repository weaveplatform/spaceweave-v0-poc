package operations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/weaveplatform/spaceweave/api"
	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/store"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/fs"
	operator "github.com/weaveplatform/spaceweave/internal/transport/gen/operator"
)

const svg = `<svg xmlns="http://www.w3.org/2000/svg"/>`

type brandServer struct {
	t      *testing.T
	s      *Server
	schema *openapi3.SchemaRef
}

func newBrandServer(t *testing.T, editable bool) *brandServer {
	t.Helper()
	blobs, err := fs.New(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.New(t.TempDir(), blobs, &brandapi.Brand{Name: "Acme"}, editable)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := openapi3.NewLoader().LoadFromData(api.Operator)
	if err != nil {
		t.Fatal(err)
	}
	return &brandServer{t: t, s: &Server{Token: "operator-secret", Branding: b}, schema: doc.Components.Schemas["Branding"]}
}

// do sends a request and, on success, checks the reply against the
// Branding schema and returns it.
func (b *brandServer) do(method, path, contentType string, body io.Reader) (int, map[string]any, string) {
	b.t.Helper()
	req := httptest.NewRequest(method, "/operator/v1"+path, body)
	req.Header.Set("Authorization", "Bearer operator-secret")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	b.s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		return w.Code, nil, w.Body.String()
	}
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		b.t.Fatal(err)
	}
	if err := b.schema.Value.VisitJSON(v); err != nil {
		b.t.Fatalf("reply violates the Branding schema: %v\n%s", err, w.Body.String())
	}
	return w.Code, v, w.Body.String()
}

func (b *brandServer) save(basedOn, brand string) (int, map[string]any, string) {
	return b.do(http.MethodPut, "/branding", "application/json",
		strings.NewReader(`{"basedOn":"`+basedOn+`","brand":`+brand+`}`))
}

func TestUnitOperatorBranding(t *testing.T) {
	b := newBrandServer(t, true)
	code, v, _ := b.do(http.MethodGet, "/branding", "", nil)
	if code != 200 || v["name"] != "Acme" || v["source"] != "config" {
		t.Fatal(code, v)
	}
	first := v["version"].(string)
	code, v, body := b.save(first, `{"name":"Acme Workplace","themes":[{"id":"acme","title":"Acme","mode":"dark","tokens":{"accent":"#35c79a"}}],"defaultDark":"acme"}`)
	if code != 200 || v["name"] != "Acme Workplace" || v["source"] != "edited" {
		t.Fatal(code, body)
	}
	version := v["version"].(string)
	if code, _, body := b.save(first, `{"name":"Late"}`); code != 409 || !strings.Contains(body, "state-conflict") {
		t.Errorf("stale save: %d %s", code, body)
	}
	code, _, body = b.save(version, `{"themes":[{"id":"x","title":"X","mode":"light","tokens":{"accent":"red;}"}}]}`)
	if code != 422 || !strings.Contains(body, `accent: \"red;}\" is not a CSS colour`) {
		t.Errorf("bad colour: %d %s", code, body)
	}
	for _, bad := range []string{`{"basedOn":"x","brand":{"colour":"red"}}`, `{"basedOn":"x","brand":{}} trailing`, `[`, ``} {
		code, _, body := b.do(http.MethodPut, "/branding", "application/json", strings.NewReader(bad))
		if code != 400 {
			t.Errorf("%q: %d %s", bad, code, body)
		}
	}
	big := `{"basedOn":"x","brand":{"name":"` + strings.Repeat("a", maxBody) + `"}}`
	if code, _, _ := b.do(http.MethodPut, "/branding", "application/json", strings.NewReader(big)); code != 413 {
		t.Errorf("huge body: %d", code)
	}
	code, v, body = b.do(http.MethodPut, "/branding/logos/full?basedOn="+version, "application/octet-stream", strings.NewReader(svg))
	if code != 200 {
		t.Fatal(code, body)
	}
	logo := v["logos"].(map[string]any)["full"].(map[string]any)
	if logo["type"] != "image/svg+xml" || !strings.HasPrefix(logo["url"].(string), BrandAssets) {
		t.Errorf("logo %v", logo)
	}
	version = v["version"].(string)
	if code, _, body := b.do(http.MethodPut, "/branding/logos/full?basedOn="+version, "application/octet-stream", strings.NewReader("GIF89a")); code != 422 {
		t.Errorf("gif: %d %s", code, body)
	}
	huge := strings.NewReader(svg + strings.Repeat(" ", 600<<10))
	if code, _, body := b.do(http.MethodPut, "/branding/logos/full?basedOn="+version, "application/octet-stream", huge); code != 413 {
		t.Errorf("huge logo: %d %s", code, body)
	}
	if code, _, _ := b.do(http.MethodPut, "/branding/logos/banner?basedOn="+version, "application/octet-stream", strings.NewReader(svg)); code != 400 {
		t.Errorf("unknown slot: %d", code)
	}
	code, v, body = b.do(http.MethodDelete, "/branding/logos/full?basedOn="+version, "", nil)
	if code != 200 || len(v["logos"].(map[string]any)) != 0 {
		t.Fatal(code, body)
	}
	code, v, _ = b.do(http.MethodDelete, "/branding", "", nil)
	if code != 200 || v["name"] != "Acme" || v["source"] != "config" {
		t.Errorf("reset: %d %v", code, v)
	}
}

func TestUnitOperatorBrandingFrozenAndAbsent(t *testing.T) {
	b := newBrandServer(t, false)
	code, v, _ := b.do(http.MethodGet, "/branding", "", nil)
	if code != 200 || v["editable"] != false {
		t.Fatal(code, v)
	}
	if code, _, body := b.save(v["version"].(string), `{"name":"x"}`); code != 403 || !strings.Contains(body, "branding.editable") {
		t.Errorf("frozen: %d %s", code, body)
	}
	if code, _, _ := b.do(http.MethodDelete, "/branding", "", nil); code != 403 {
		t.Errorf("frozen reset: %d", code)
	}
	b.s.Branding = nil
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if code, _, _ := b.do(m, "/branding", "", nil); code != 404 {
			t.Errorf("%s without branding: %d", m, code)
		}
	}
	// The product token never reaches the branding routes.
	req := httptest.NewRequest(http.MethodPut, "/operator/v1/branding", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer product-secret")
	w := httptest.NewRecorder()
	b.s.Handler().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("product token: %d", w.Code)
	}
}

func TestUnitBrandFailure(t *testing.T) {
	many := make([]string, maxProblems+5)
	for i := range many {
		many[i] = "p"
	}
	for err, want := range map[error]string{
		&brandapi.InvalidError{Problems: many}:          "and 5 more",
		brandapi.ErrNotFound:                            "no such logo",
		errors.New("/private/disk: input/output error"): "temporarily unavailable",
	} {
		got := brandFailure(err).Error()
		if !strings.Contains(got, want) || strings.Contains(got, "private") {
			t.Errorf("%v: %q", err, got)
		}
	}
	// SaveBranding without the strict decoder's body is refused, not a panic.
	if _, err := (&Server{}).SaveBranding(context.Background(), operator.SaveBrandingRequestObject{}); err == nil {
		t.Error("no body accepted")
	}
}
