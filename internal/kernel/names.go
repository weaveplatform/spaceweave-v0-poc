package kernel

import "strings"

// MaxSlug is the longest Slug.
const MaxSlug = 40

// Slug is name in lowercase ASCII letters, digits and single hyphens, at
// most MaxSlug characters, so an id made from it reads well in a URL or a
// log; fallback when nothing of name is left.
func Slug(name, fallback string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() > MaxSlug {
			break
		}
	}
	s := b.String()
	if len(s) > MaxSlug {
		s = s[:MaxSlug]
	}
	if s = strings.Trim(s, "-"); s == "" {
		return fallback
	}
	return s
}

// Clamp is the page size for a requested count: def when it is 0 or less,
// and at most most.
func Clamp(requested, def, most int) int {
	if requested <= 0 {
		return def
	}
	return min(requested, most)
}
