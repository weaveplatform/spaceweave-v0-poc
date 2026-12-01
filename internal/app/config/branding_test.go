package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
)

func TestUnitBrandingFile(t *testing.T) {
	logo := filepath.Join(t.TempDir(), "logo.svg")
	if err := os.WriteFile(logo, []byte("<svg/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(write(t, `
branding:
  name: Acme Spaces
  tagline: Workplace planning
  organization: Acme Ltd
  support: {url: https://help.acme.example, label: Help}
  logos: {full: `+logo+`}
  defaultTheme: {light: acme-light}
  themes:
    - id: acme-light
      title: Acme light
      mode: light
      tokens: {accent: "#0a7d5a", mastheadBg: "#0b2b26", font: "Inter, system-ui, sans-serif"}
  editable: false
`), true, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	b := c.Branding.Brand()
	if b == nil || b.Name != "Acme Spaces" || b.Support.Label != "Help" || b.DefaultLight != "acme-light" ||
		len(b.Themes) != 1 || b.Themes[0].Mode != brandapi.Light || b.Themes[0].Tokens["accent"] != "#0a7d5a" ||
		c.Branding.Editable {
		t.Fatalf("%+v", b)
	}
	if files := c.Branding.Files(); len(files) != 1 || files[brandapi.LogoFull] != logo {
		t.Errorf("files %v", files)
	}
}

func TestUnitBrandingDefaults(t *testing.T) {
	c := Default()
	if c.Branding.Brand() != nil || !c.Branding.Editable || len(c.Branding.Files()) != 0 {
		t.Errorf("default branding %+v", c.Branding)
	}
	// A logo alone is a brand.
	c.Branding.Logos.Icon = "icon.png"
	if c.Branding.Brand() == nil {
		t.Error("a brand with only a logo was dropped")
	}
}

func TestUnitBrandingInvalid(t *testing.T) {
	// Load validates, so every problem comes back from it at once.
	_, err := Load(write(t, `
branding:
  support: {url: "javascript:alert(1)"}
  logos: {favicon: /no/such/favicon.ico}
  defaultTheme: {dark: night}
  themes:
    - {id: night, title: Night, mode: light, tokens: {accent: "red; background: url(x)", glow: "#fff"}}
`), true, env(nil))
	for _, want := range []string{
		"branding: support: url must be an absolute http or https URL",
		`branding: theme "night": accent:`,
		"branding: theme \"night\": glow is not a theme token",
		`branding: defaultDark: "night" is not a dark theme of this brand`,
		"branding.logos.favicon: /no/such/favicon.ico is not a readable file",
	} {
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	// Unknown keys in the section are refused like anywhere else.
	if _, err := Load(write(t, "branding:\n  colour: red\n"), true, env(nil)); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown key: %v", err)
	}
}
