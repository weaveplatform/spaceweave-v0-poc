package config

import (
	"os"

	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/core"
)

// Branding is the brand the page shows until an operator edits it (and
// after a reset). Empty, the page is Spaceweave's own. Theme token names
// and values are checked by internal/branding/core, which also checks
// operators' edits, so the file and the UI accept the same brands.
type Branding struct {
	Name         string        `yaml:"name"`
	Tagline      string        `yaml:"tagline"`
	Organization string        `yaml:"organization"`
	Support      *BrandSupport `yaml:"support"`
	// Logos are image files, relative to the working directory like the
	// other paths here; serve stores them in the blob store at start-up.
	Logos        BrandLogos    `yaml:"logos"`
	DefaultTheme BrandDefaults `yaml:"defaultTheme"`
	Themes       []BrandTheme  `yaml:"themes"`
	// Editable lets operators change the brand in the page and through the
	// operator API. False makes this file the only way.
	Editable bool `yaml:"editable"`
}

// BrandSupport is the help link.
type BrandSupport struct {
	URL   string `yaml:"url"`
	Label string `yaml:"label"`
}

// BrandLogos are the logo files.
type BrandLogos struct {
	Full    string `yaml:"full"`
	Icon    string `yaml:"icon"`
	Favicon string `yaml:"favicon"`
}

// BrandDefaults are the themes Auto picks by the system's mode.
type BrandDefaults struct {
	Light string `yaml:"light"`
	Dark  string `yaml:"dark"`
}

// BrandTheme is one named theme.
type BrandTheme struct {
	ID     string            `yaml:"id"`
	Title  string            `yaml:"title"`
	Mode   string            `yaml:"mode"`
	Tokens map[string]string `yaml:"tokens"`
}

// Files are the logo files by slot, leaving out the empty ones.
func (b Branding) Files() map[brandapi.LogoKind]string {
	out := map[brandapi.LogoKind]string{}
	for k, path := range map[brandapi.LogoKind]string{
		brandapi.LogoFull: b.Logos.Full, brandapi.LogoIcon: b.Logos.Icon, brandapi.Favicon: b.Logos.Favicon,
	} {
		if path != "" {
			out[k] = path
		}
	}
	return out
}

// Brand is the configured brand without its logos (serve adds those once
// stored), or nil when the file sets none.
func (b Branding) Brand() *brandapi.Brand {
	out := brandapi.Brand{
		Name: b.Name, Tagline: b.Tagline, Organization: b.Organization,
		DefaultLight: b.DefaultTheme.Light, DefaultDark: b.DefaultTheme.Dark,
	}
	if b.Support != nil {
		out.Support = &brandapi.Support{URL: b.Support.URL, Label: b.Support.Label}
	}
	for _, t := range b.Themes {
		out.Themes = append(out.Themes, brandapi.Theme{ID: t.ID, Title: t.Title, Mode: brandapi.Mode(t.Mode), Tokens: t.Tokens})
	}
	if out.Name == "" && out.Tagline == "" && out.Organization == "" && out.Support == nil && len(out.Themes) == 0 &&
		out.DefaultLight == "" && out.DefaultDark == "" && len(b.Files()) == 0 {
		return nil
	}
	return &out
}

func (b Branding) validate(bad func(string, ...any)) {
	if brand := b.Brand(); brand != nil {
		for _, p := range core.Check(*brand) {
			bad("branding: %s", p)
		}
	}
	for _, k := range brandapi.LogoKinds {
		if path, ok := b.Files()[k]; ok {
			if st, err := os.Stat(path); err != nil || st.IsDir() {
				bad("branding.logos.%s: %s is not a readable file", k, path)
			}
		}
	}
}
