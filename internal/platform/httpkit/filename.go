package httpkit

import "strings"

// unreservedAllowed are RFC 3986's unreserved characters: letters, digits
// and -._~.
var unreservedAllowed = func() (set [256]bool) {
	for _, c := range []byte("-._~") {
		set[c] = true
	}
	for c := range 256 {
		set[c] = set[c] || isAlphaNum(byte(c))
	}
	return set
}()

// EncodeUnreserved percent-encodes every byte of s except RFC 3986's
// unreserved characters, in upper-case hex, for a Content-Disposition
// filename* value (RFC 8187). url.PathEscape is not enough: it keeps
// sub-delimiters such as '+' and ';', and a ';' would end the parameter.
func EncodeUnreserved(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		c := s[i]
		if unreservedAllowed[c] {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// quotedPairs escapes the two characters a quoted-string cannot hold bare
// (RFC 9110 section 5.6.4).
var quotedPairs = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// EscapeQuoted escapes a quote or a backslash in s as a quoted pair, so that
// a file name cannot end a filename="..." parameter early.
func EscapeQuoted(s string) string { return quotedPairs.Replace(s) }

// PrintableASCII reports whether every byte of s is printable ASCII, ' ' to
// '~': such a name can go into filename="..." as it is, and any other needs
// filename*.
func PrintableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

func isAlphaNum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}
