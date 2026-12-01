package sdk

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

func TestUnitBranding(t *testing.T) {
	router := chi.NewRouter()
	reply := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/branding" && r.Header.Get("Authorization") != "Bearer op" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		jsonReply(w, map[string]any{"name": "Acme", "logos": map[string]any{}, "source": "edited", "editable": true, "version": r.Method + r.URL.RawQuery})
	}
	router.Get("/api/v1/branding", reply)
	router.Get("/api/v1/branding/theme.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, ":root{}")
	})
	router.Get("/operator/v1/branding", reply)
	router.Delete("/operator/v1/branding", reply)
	router.Put("/operator/v1/branding", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"basedOn":"v1","brand":{"name":"Acme"}}`+"\n" && string(body) != `{"basedOn":"v1","brand":{"name":"Acme"}}` {
			t.Errorf("save body %q", body)
		}
		reply(w, r)
	})
	router.Put("/operator/v1/branding/logos/{kind}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if chi.URLParam(r, "kind") != "icon" || string(body) != "<svg/>" || r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("logo %s %q", chi.URLParam(r, "kind"), body)
		}
		reply(w, r)
	})
	router.Delete("/operator/v1/branding/logos/{kind}", reply)
	c := clientFor(t, router, WithOperatorToken("op"))
	ctx := t.Context()
	if b, err := c.GetBranding(ctx); err != nil || *b.Name != "Acme" {
		t.Fatalf("%+v %v", b, err)
	}
	resp, err := c.GetBrandingTheme(ctx)
	if err != nil {
		t.Fatal(err)
	}
	css, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(css) != ":root{}" {
		t.Errorf("css %q", css)
	}
	if b, err := c.OperatorBranding(ctx); err != nil || b.Version != "GET" {
		t.Fatalf("%+v %v", b, err)
	}
	name := "Acme"
	if _, err := c.SaveBranding(ctx, "v1", operator.BrandInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if b, err := c.PutLogo(ctx, "v1", LogoIcon, strings.NewReader("<svg/>")); err != nil || b.Version != "PUTbasedOn=v1" {
		t.Fatalf("%+v %v", b, err)
	}
	if b, err := c.RemoveLogo(ctx, "v2", LogoFull); err != nil || b.Version != "DELETEbasedOn=v2" {
		t.Fatalf("%+v %v", b, err)
	}
	if b, err := c.ResetBranding(ctx); err != nil || b.Version != "DELETE" {
		t.Fatalf("%+v %v", b, err)
	}
	for _, err := range []error{
		func() error { _, err := c.PutLogo(ctx, "v", "banner", strings.NewReader("x")); return err }(),
		func() error { _, err := c.RemoveLogo(ctx, "v", "banner"); return err }(),
		func() error {
			_, err := c.PutLogo(ctx, "v", LogoFull, strings.NewReader(strings.Repeat("x", maxLogo+1)))
			return err
		}(),
	} {
		if !errors.Is(err, ErrInput) {
			t.Errorf("want ErrInput, got %v", err)
		}
	}
	if _, err := c.PutLogo(ctx, "v", LogoFull, failing{}); err == nil {
		t.Error("a failed read was sent")
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("disk gone") }
