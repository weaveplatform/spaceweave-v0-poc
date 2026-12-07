package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/store"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/fs"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`

func brandFixture(t *testing.T) (*fixture, *store.Store) {
	t.Helper()
	f := productFixture(t)
	blobs, err := fs.New(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.New(t.TempDir(), blobs, &brandapi.Brand{
		Name: "Acme",
		Themes: []brandapi.Theme{{
			ID: "acme-light", Title: "Acme light", Mode: brandapi.Light,
			Tokens: map[string]string{"accent": "#0a7d5a"},
		}},
		DefaultLight: "acme-light",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Branding = s
	f.h = f.srv.ProductHandler()
	return f, s
}

func (f *fixture) brand(path string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(httptest.NewRequest(http.MethodGet, productPrefix+path, nil))
}

func TestUnitProductBranding(t *testing.T) {
	f, s := brandFixture(t)
	w := f.brand("/branding")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Acme"`) || !strings.Contains(w.Body.String(), `"source":"config"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	w = f.brand("/branding/theme.css")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/css; charset=utf-8" ||
		w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(w.Body.String(), "--accent: #0a7d5a;") {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body.String())
	}
	if w := f.brand("/branding/favicon"); w.Code != 404 {
		t.Fatalf("favicon with no logos: %d", w.Code)
	}
	st, err := s.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st, err = s.PutLogo(context.Background(), st.Version, brandapi.LogoIcon, strings.NewReader(testSVG))
	if err != nil {
		t.Fatal(err)
	}
	w = f.brand("/branding/favicon")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" || w.Body.String() != testSVG ||
		!strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("favicon %d %v", w.Code, w.Header())
	}
	sha := st.Brand.Logos[brandapi.LogoIcon].SHA256
	w = f.brand("/branding/assets/" + sha)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") ||
		!strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("asset %d %v", w.Code, w.Header())
	}
	if w := f.brand("/branding"); !strings.Contains(w.Body.String(), `"url":"`+BrandAssets+sha+`"`) {
		t.Errorf("logo link missing: %s", w.Body.String())
	}
	for path, want := range map[string]int{
		"/branding/assets/" + strings.Repeat("0", 64): 404,
		"/branding/assets/ABC":                        400,
	} {
		if w := f.brand(path); w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

func TestUnitProductBrandingResponsesMatchPublishedSchemas(t *testing.T) {
	f, s := brandFixture(t)
	st, _ := s.Get(context.Background())
	st, err := s.PutLogo(context.Background(), st.Version, brandapi.LogoFull, strings.NewReader(testSVG))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := transport.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	sha := st.Brand.Logos[brandapi.LogoFull].SHA256
	for _, test := range []struct{ path, route string }{
		{"/branding", "/branding"},
		{"/branding/theme.css", "/branding/theme.css"},
		{"/branding/favicon", "/branding/favicon"},
		{"/branding/assets/" + sha, "/branding/assets/{sha}"},
		{"/branding/assets/" + strings.Repeat("0", 64), "/branding/assets/{sha}"},
	} {
		request := httptest.NewRequest(http.MethodGet, productPrefix+test.path, nil)
		response := f.do(request)
		item := spec.Paths.Value(test.route)
		input := &openapi3filter.ResponseValidationInput{
			RequestValidationInput: &openapi3filter.RequestValidationInput{
				Request: request,
				Route:   &routers.Route{Spec: spec, Path: test.route, PathItem: item, Method: http.MethodGet, Operation: item.Get},
			},
			Status: response.Code, Header: response.Header(),
			Options: &openapi3filter.Options{ExcludeResponseBody: response.Header().Get("Content-Type") != "application/json" &&
				!strings.HasPrefix(response.Header().Get("Content-Type"), "application/problem+json")},
		}
		if err := openapi3filter.ValidateResponse(t.Context(), input.SetBodyBytes(response.Body.Bytes())); err != nil {
			t.Errorf("%s violates published schema: %s: %v", test.path, response.Body.String(), err)
		}
	}
}

type brokenBrand struct{ brandapi.Service }

func (brokenBrand) Get(context.Context) (brandapi.Settings, error) {
	return brandapi.Settings{}, errors.New("/private/.branding.json: permission denied")
}
func (brokenBrand) CSS(context.Context) ([]byte, error) { return nil, errors.New("/private") }
func (brokenBrand) Logo(context.Context, brandapi.LogoKind) (io.ReadSeekCloser, brandapi.Logo, error) {
	return nil, brandapi.Logo{}, errors.New("/private")
}

func (brokenBrand) Asset(context.Context, string) (io.ReadSeekCloser, brandapi.Logo, error) {
	return nil, brandapi.Logo{}, errors.New("/private")
}

func TestUnitProductBrandingUnavailable(t *testing.T) {
	f := productFixture(t)
	paths := []string{"/branding", "/branding/theme.css", "/branding/favicon", "/branding/assets/" + strings.Repeat("a", 64)}
	for _, p := range paths {
		if w := f.brand(p); w.Code != 404 {
			t.Errorf("no branding: %s %d", p, w.Code)
		}
	}
	f.srv.Branding = brokenBrand{}
	f.h = f.srv.ProductHandler()
	for _, p := range paths {
		if w := f.brand(p); w.Code != 503 || strings.Contains(w.Body.String(), "private") {
			t.Errorf("broken: %s %d %s", p, w.Code, w.Body.String())
		}
	}
}
