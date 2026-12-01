package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/fs"
)

func TestUnitOpenBranding(t *testing.T) {
	dir := t.TempDir()
	blobs, err := fs.New(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	logo := filepath.Join(dir, "logo.svg")
	if err := os.WriteFile(logo, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Output = dir
	// No brand: the built-in one.
	s, err := OpenBranding(t.Context(), c, blobs)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Get(t.Context()); st.Source != brandapi.Builtin {
		t.Errorf("source %s", st.Source)
	}
	c.Branding.Name = "Acme"
	s, err = OpenBranding(t.Context(), c, blobs)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Get(t.Context()); st.Brand.Name != "Acme" || st.Brand.Logos != nil {
		t.Errorf("%+v", st.Brand)
	}
	c.Branding.Logos.Full = logo
	s, err = OpenBranding(t.Context(), c, blobs)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Get(t.Context()); st.Brand.Logos[brandapi.LogoFull].Type != "image/svg+xml" {
		t.Errorf("%+v", st.Brand.Logos)
	}
	c.Branding.Logos.Icon = filepath.Join(dir, "missing.png")
	if _, err := OpenBranding(t.Context(), c, blobs); err == nil || !strings.Contains(err.Error(), "missing.png") {
		t.Errorf("missing logo: %v", err)
	}
	c.Branding.Logos.Icon = ""
	c.Branding.DefaultTheme.Light = "nope"
	if _, err := OpenBranding(t.Context(), c, blobs); err == nil {
		t.Error("an invalid brand opened")
	}
}
