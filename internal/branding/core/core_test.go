package core

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/branding/api"
)

func TestUnitTokensMatchThePageAndTheContract(t *testing.T) {
	var names, vars []string
	for _, tok := range Tokens {
		names = append(names, tok.Name)
		vars = append(vars, tok.Var)
	}
	js, err := os.ReadFile("../../../web/floorplan-iso/js/brand/tokens.js")
	if err != nil {
		t.Fatal(err)
	}
	body := regexp.MustCompile(`(?s)BRAND_TOKENS = \{(.*?)\};`).FindSubmatch(js)
	if body == nil {
		t.Fatal("no BRAND_TOKENS in tokens.js")
	}
	var jsNames, jsVars []string
	for _, m := range regexp.MustCompile(`(\w+): '(--[\w-]+)'`).FindAllSubmatch(body[1], -1) {
		jsNames, jsVars = append(jsNames, string(m[1])), append(jsVars, string(m[2]))
	}
	if !slices.Equal(names, jsNames) || !slices.Equal(vars, jsVars) {
		t.Errorf("tokens.js has %v %v, core %v %v", jsNames, jsVars, names, vars)
	}
	for _, spec := range []string{"../../../api/src/api/paths-branding.yaml", "../../../api/src/operator/paths-branding.yaml"} {
		data, err := os.ReadFile(spec)
		if err != nil {
			t.Fatal(err)
		}
		at := strings.Index(string(data), "      tokens:")
		end := strings.Index(string(data)[at:], "        type: object")
		var got []string
		for _, m := range regexp.MustCompile(`\n            (\w+):\n`).FindAllStringSubmatch(string(data)[at:at+end], -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, names) {
			t.Errorf("%s tokens %v, want %v", spec, got, names)
		}
	}
}

func TestUnitCheckValue(t *testing.T) {
	good := map[Kind][]string{
		Colour: {"#fff", "#0a7d5aff", "#0A7D5A", "rgb(10, 125, 90)", "rgb(10 125 90 / 50%)", "hsl(160deg 85% 27%)", "transparent"},
		Paint: {
			"#123456",
			"linear-gradient(90deg, #0b2b26 0%, #114d43 100%)",
			"radial-gradient(120% 90% at 50% 35%, #ffffff 0%, rgb(233, 236, 239) 70%)",
		},
		Font:   {"Inter, system-ui, sans-serif", `"Segoe UI", Roboto`, "IBM Plex Sans"},
		Length: {"0px", "8px", "24px", "6.5px"},
	}
	bad := map[Kind][]string{
		Colour: {
			"", "red", "#ggg", "#12345", "rgb(1,2,3);background:url(x)", "rgb(1,2,3)}", "var(--x)",
			"rgb(calc(1),2,3)", "expression(alert(1))", strings.Repeat("#fff", 100),
		},
		Paint: {
			"url(https://x/y.png)", "linear-gradient(red, url(x))", "linear-gradient(#fff, #000", "linear-gradient(#fff, #000))",
			"radial-gradient(#fff, image(x))", `linear-gradient(#fff, "x")`, "linear-gradient(#fff; color: red)",
			"linear-gradient((#fff))", "conic-gradient(#fff, #000)", "linear-gradient(rgb(rgb(rgb(1))))",
		},
		Font:   {"Inter; color: red", `"Inter`, "Comic Sans}", strings.Repeat("a,", 11) + "a", "x\\y", ""},
		Length: {"8", "25px", "8em", "-1px", "8px;"},
	}
	for k, vs := range good {
		for _, v := range vs {
			if !CheckValue(k, v) {
				t.Errorf("kind %d refused %q", k, v)
			}
		}
	}
	for k, vs := range bad {
		for _, v := range vs {
			if CheckValue(k, v) {
				t.Errorf("kind %d accepted %q", k, v)
			}
		}
	}
	if CheckValue(Kind(99), "#fff") {
		t.Error("an unknown kind accepted a value")
	}
}

func acme() api.Brand {
	return api.Brand{
		Name: "Acme Spaces", Tagline: "Workplace planning", Organization: "Acme Ltd",
		Support: &api.Support{URL: "https://help.acme.example", Label: "Help"},
		Themes: []api.Theme{
			{ID: "acme-light", Title: "Acme light", Mode: api.Light, Tokens: map[string]string{
				"accent": "#0a7d5a", "mastheadBg": "#0b2b26", "font": "Inter, system-ui, sans-serif",
			}},
			{ID: "acme-dark", Title: "Acme dark", Mode: api.Dark, Tokens: map[string]string{"accent": "#35c79a"}},
		},
		DefaultLight: "acme-light", DefaultDark: "acme-dark",
		Logos: map[api.LogoKind]api.Logo{api.LogoFull: {SHA256: strings.Repeat("a", 64), Type: "image/svg+xml", Size: 120}},
	}
}

func TestUnitCheck(t *testing.T) {
	if p := Check(acme()); p != nil {
		t.Fatalf("acme: %v", p)
	}
	if Validate(acme()) != nil || Check(api.Brand{}) != nil {
		t.Fatal("valid brands refused")
	}
	b := acme()
	b.Name = strings.Repeat("n", 61)
	b.Tagline = "line\nbreak"
	b.Support = &api.Support{URL: "javascript:alert(1)", Label: strings.Repeat("l", 41)}
	b.Themes = append(b.Themes,
		api.Theme{ID: "Bad_ID", Title: "x", Mode: api.Light},
		api.Theme{ID: "dark", Title: "x", Mode: api.Dark},
		api.Theme{ID: "acme-dark", Title: " ", Mode: "sepia", Tokens: map[string]string{"accent": "red", "shadow": "#000"}},
	)
	b.DefaultLight = "acme-dark"
	b.DefaultDark = "nope"
	b.Logos = map[api.LogoKind]api.Logo{"banner": {}, api.Favicon: {SHA256: "x", Type: "image/gif", Size: 1}}
	got := Check(b)
	for _, want := range []string{
		"name: longer than 60 characters",
		"tagline: contains control characters",
		"support: url must be an absolute http or https URL",
		"support: label: longer than 40 characters",
		`theme 3: id "Bad_ID" must be lowercase letters, digits and hyphens`,
		`theme 4: id "dark" is a built-in choice`,
		`theme 5: id "acme-dark" is used twice`,
		"theme 5: needs a title",
		"theme 5: mode must be light or dark",
		`theme 5: accent: "red" is not a CSS colour (#hex, rgb(), hsl() or transparent)`,
		"theme 5: shadow is not a theme token",
		`defaultLight: "acme-dark" is not a light theme of this brand`,
		`defaultDark: "nope" is not a dark theme of this brand`,
		`logos: "banner" is not a logo slot`,
		"logos: favicon is not a stored logo",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	err := Validate(b)
	var inv *api.InvalidError
	if !errors.Is(err, api.ErrInvalid) || !errors.As(err, &inv) || len(inv.Problems) != len(got) ||
		!strings.Contains(err.Error(), "name: longer") {
		t.Errorf("Validate: %v", err)
	}
	many := api.Brand{Themes: make([]api.Theme, MaxThemes+1)}
	if !slices.Contains(Check(many), "themes: more than 20") {
		t.Error("too many themes allowed")
	}
	for _, d := range []string{"a CSS colour or gradient", "a font-family list", "a radius from 0px to 24px"} {
		if !slices.Contains([]string{describe(Paint), describe(Font), describe(Length)}, d) {
			t.Errorf("describe lost %q", d)
		}
	}
}

func TestUnitRenderCSS(t *testing.T) {
	want := `/* The brand's themes, generated by the server (internal/branding/core). */
@media (prefers-color-scheme: light) {
  :root:not([data-theme-mode]) {
    --accent: #0a7d5a;
    --masthead-bg: #0b2b26;
    --font-ui: Inter, system-ui, sans-serif;
  }
}
@media (prefers-color-scheme: dark) {
  :root:not([data-theme-mode]) {
    --accent: #35c79a;
  }
}
:root[data-theme-name="acme-light"] {
  --accent: #0a7d5a;
  --masthead-bg: #0b2b26;
  --font-ui: Inter, system-ui, sans-serif;
}
:root[data-theme-name="acme-dark"] {
  --accent: #35c79a;
}
`
	if got := string(RenderCSS(acme())); got != want {
		t.Errorf("css:\n%s\nwant:\n%s", got, want)
	}
	// No defaults, or a default with nothing to set, adds no Auto block.
	b := acme()
	b.DefaultLight, b.Themes[1].Tokens = "", nil
	got := string(RenderCSS(b))
	if strings.Contains(got, "@media") || !strings.Contains(got, `:root[data-theme-name="acme-dark"] {`+"\n}") {
		t.Errorf("css:\n%s", got)
	}
	if got := string(RenderCSS(api.Brand{})); strings.Count(got, "\n") != 1 {
		t.Errorf("empty brand css:\n%s", got)
	}
}

func TestUnitResolveAndVersion(t *testing.T) {
	file, edit := acme(), acme()
	edit.Name = "Edited"
	for _, c := range []struct {
		file, edit *api.Brand
		name       string
		src        api.Source
	}{
		{nil, nil, "", api.Builtin},
		{&file, nil, "Acme Spaces", api.Config},
		{&file, &edit, "Edited", api.Edited},
		{nil, &edit, "Edited", api.Edited},
	} {
		b, s := Resolve(c.file, c.edit)
		if b.Name != c.name || s != c.src {
			t.Errorf("Resolve: %q %s, want %q %s", b.Name, s, c.name, c.src)
		}
	}
	v := Version(file, api.Config, true)
	if len(v) != 20 || v != Version(acme(), api.Config, true) {
		t.Errorf("version %q not stable", v)
	}
	for _, other := range []string{Version(edit, api.Config, true), Version(file, api.Edited, true), Version(file, api.Config, false)} {
		if other == v {
			t.Error("a different state has the same version")
		}
	}
}

func TestUnitSniff(t *testing.T) {
	for want, cases := range map[string][]string{
		"image/png":    {"\x89PNG\r\n\x1a\n\x00\x00"},
		"image/webp":   {"RIFF\x10\x00\x00\x00WEBPVP8 "},
		"image/x-icon": {"\x00\x00\x01\x00\x01\x00\x10\x10"},
		"image/svg+xml": {
			`<svg xmlns="http://www.w3.org/2000/svg"/>`,
			"\xef\xbb\xbf  <?xml version=\"1.0\"?>\n<!-- made by hand -->\n<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\">\n<SVG>",
			"<svg>caf\xc3", // cut mid-character by the sniff window
		},
		"": {
			"", "GIF89a", "RIFF\x10\x00\x00\x00WAVE", "\x00\x00\x01\x00\x00\x00", "<html><svg>", "<svg", "<svgx>",
			"<?xml version=\"1.0\"", "<!-- never closed", "<svg>\x00", "\xff\xfe<\x00s\x00", "<!DOCTYPE html",
		},
	} {
		for _, c := range cases {
			if got := Sniff([]byte(c)); got != want {
				t.Errorf("Sniff(%q) = %q, want %q", c, got, want)
			}
		}
	}
}
