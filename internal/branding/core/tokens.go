// Package core holds the Branding module's rules: which tokens a theme may
// set and what values they take, how the brand in force is chosen, and the
// stylesheet the page loads for it. Nothing here does I/O.
package core

// Kind is what sort of CSS value a token takes, and so how it is checked.
type Kind int

// The kinds.
const (
	Colour Kind = iota // a colour: #hex, rgb(), hsl() or transparent
	Paint              // a colour or a linear or radial gradient of colours
	Font               // a font-family list
	Length             // a corner radius in px
)

// Token is one value a theme may set: its name in a theme and the custom
// property it sets.
type Token struct {
	Name, Var string
	Kind      Kind
}

// Tokens are every token a theme may set, in the order the stylesheet lists
// them. They must match BRAND_TOKENS in web/floorplan-iso/js/brand/tokens.js
// and the BrandTheme schema in api/src/*/paths-branding.yaml; a test reads
// all three.
var Tokens = []Token{
	{"bg", "--bg", Colour},
	{"bgStage", "--bg-stage", Paint},
	{"panel", "--panel", Colour},
	{"ink", "--ink", Colour},
	{"muted", "--muted", Colour},
	{"line", "--line", Colour},
	{"accent", "--accent", Colour},
	{"accentInk", "--accent-ink", Colour},
	{"danger", "--danger", Colour},
	{"edge", "--edge", Colour},
	{"mastheadBg", "--masthead-bg", Colour},
	{"mastheadInk", "--masthead-ink", Colour},
	{"font", "--font-ui", Font},
	{"radius", "--radius", Length},
}

func token(name string) (Token, bool) {
	for _, t := range Tokens {
		if t.Name == name {
			return t, true
		}
	}
	return Token{}, false
}
