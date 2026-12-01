package core

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/weaveplatform/spaceweave/internal/branding/api"
)

// Limits. MaxLogo must match the operator contract's description and
// js/brand's upload check.
const (
	MaxLogo    = 512 << 10
	MaxThemes  = 20
	maxValue   = 300
	maxName    = 60
	maxText    = 80
	maxTitle   = 40
	maxLabel   = 40
	maxURL     = 500
	maxFamilys = 10
)

var (
	themeID = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	// reserved are the picker's own choices (js/brand/tokens.js BUILTIN_THEMES
	// and theme.js AUTO), which a brand theme must not shadow.
	reserved = []string{"light", "dark", "auto"}

	hexColour  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	funcColour = regexp.MustCompile(`^(?:rgba?|hsla?)\((?:[0-9.%,/ +-]|deg|g?rad|turn)+\)$`)
	// paintChars is everything a gradient may hold. Without quotes, colons,
	// semicolons, braces or backslashes a value cannot end its declaration
	// or open a string; checkPaint limits the functions it may call, which
	// keeps out url() and image().
	paintChars = regexp.MustCompile(`^[a-zA-Z0-9#.%,/ ()+-]+$`)
	paintFunc  = regexp.MustCompile(`([a-zA-Z-]+)\(`)
	paintFuncs = []string{"linear-gradient", "radial-gradient", "rgb", "rgba", "hsl", "hsla"}
	family     = regexp.MustCompile(`^(?:"[A-Za-z0-9 _-]{1,60}"|[A-Za-z0-9_-]{1,40}(?: [A-Za-z0-9_-]{1,40}){0,5})$`)
	radius     = regexp.MustCompile(`^(?:[0-9]|1[0-9]|2[0-4])(?:\.[0-9]{1,2})?px$`)
	sha256Hex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// LogoTypes are the image types a logo may be, as Sniff names them.
var LogoTypes = []string{"image/png", "image/webp", "image/x-icon", "image/svg+xml"}

// CheckValue says whether v is a valid value for a token of kind k.
func CheckValue(k Kind, v string) bool {
	if v == "" || len(v) > maxValue {
		return false
	}
	switch k {
	case Colour:
		return colour(v)
	case Paint:
		return colour(v) || gradient(v)
	case Font:
		return fontList(v)
	case Length:
		return radius.MatchString(v)
	}
	return false
}

func colour(v string) bool {
	return v == "transparent" || hexColour.MatchString(v) || funcColour.MatchString(v)
}

func gradient(v string) bool {
	if !paintChars.MatchString(v) ||
		(!strings.HasPrefix(v, "linear-gradient(") && !strings.HasPrefix(v, "radial-gradient(")) ||
		!strings.HasSuffix(v, ")") {
		return false
	}
	depth := 0
	for _, r := range v {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth < 0 || depth > 2 {
			return false
		}
	}
	if depth != 0 {
		return false
	}
	for _, m := range paintFunc.FindAllStringSubmatch(v, -1) {
		if !slices.Contains(paintFuncs, m[1]) {
			return false
		}
	}
	// Every "(" must belong to an allowed function, not stand bare.
	return strings.Count(v, "(") == len(paintFunc.FindAllString(v, -1))
}

func fontList(v string) bool {
	parts := strings.Split(v, ",")
	if len(parts) > maxFamilys {
		return false
	}
	for _, p := range parts {
		if !family.MatchString(strings.TrimSpace(p)) {
			return false
		}
	}
	return true
}

// Check lists every problem with b, empty when it is valid.
func Check(b api.Brand) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	text := func(field, v string, maximum int) {
		switch {
		case utf8.RuneCountInString(v) > maximum:
			add("%s: longer than %d characters", field, maximum)
		case strings.ContainsFunc(v, unicode.IsControl):
			add("%s: contains control characters", field)
		}
	}
	text("name", b.Name, maxName)
	text("tagline", b.Tagline, maxText)
	text("organization", b.Organization, maxText)
	if s := b.Support; s != nil {
		u, err := url.Parse(s.URL)
		if len(s.URL) > maxURL || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			add("support: url must be an absolute http or https URL")
		}
		text("support: label", s.Label, maxLabel)
	}
	if len(b.Themes) > MaxThemes {
		add("themes: more than %d", MaxThemes)
	}
	modes := map[string]api.Mode{}
	for i, t := range b.Themes {
		where := fmt.Sprintf("theme %d", i+1)
		switch {
		case !themeID.MatchString(t.ID):
			add("%s: id %q must be lowercase letters, digits and hyphens", where, t.ID)
		case slices.Contains(reserved, t.ID):
			add("%s: id %q is a built-in choice", where, t.ID)
		case modes[t.ID] != "":
			add("%s: id %q is used twice", where, t.ID)
		default:
			where = fmt.Sprintf("theme %q", t.ID)
			modes[t.ID] = t.Mode
		}
		if strings.TrimSpace(t.Title) == "" {
			add("%s: needs a title", where)
		}
		text(where+": title", t.Title, maxTitle)
		if t.Mode != api.Light && t.Mode != api.Dark {
			add("%s: mode must be light or dark", where)
		}
		names := make([]string, 0, len(t.Tokens))
		for name := range t.Tokens {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			tok, ok := token(name)
			switch {
			case !ok:
				add("%s: %s is not a theme token", where, name)
			case !CheckValue(tok.Kind, t.Tokens[name]):
				add("%s: %s: %q is not %s", where, name, t.Tokens[name], describe(tok.Kind))
			}
		}
	}
	for _, d := range []struct {
		field, id string
		mode      api.Mode
	}{{"defaultLight", b.DefaultLight, api.Light}, {"defaultDark", b.DefaultDark, api.Dark}} {
		if d.id != "" && modes[d.id] != d.mode {
			add("%s: %q is not a %s theme of this brand", d.field, d.id, d.mode)
		}
	}
	for _, k := range sortedKinds(b.Logos) {
		l := b.Logos[k]
		switch {
		case !slices.Contains(api.LogoKinds, k):
			add("logos: %q is not a logo slot", k)
		case !sha256Hex.MatchString(l.SHA256) || !slices.Contains(LogoTypes, l.Type) ||
			l.Size <= 0 || l.Size > MaxLogo:
			add("logos: %s is not a stored logo", k)
		}
	}
	return out
}

func sortedKinds(m map[api.LogoKind]api.Logo) []api.LogoKind {
	out := make([]api.LogoKind, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func describe(k Kind) string {
	switch k {
	case Paint:
		return "a CSS colour or gradient"
	case Font:
		return "a font-family list"
	case Length:
		return "a radius from 0px to 24px"
	default:
		return "a CSS colour (#hex, rgb(), hsl() or transparent)"
	}
}

// Validate is Check as an error: nil, or an *api.InvalidError.
func Validate(b api.Brand) error {
	if problems := Check(b); len(problems) > 0 {
		return &api.InvalidError{Kind: api.ErrInvalid, Problems: problems}
	}
	return nil
}
