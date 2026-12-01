package httpkit_test

import (
	"testing"

	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

func TestUnitEncodeUnreserved(t *testing.T) {
	for in, want := range map[string]string{
		"plan-1_a.b~c.png": "plan-1_a.b~c.png",
		"a b+c;d.png":      "a%20b%2Bc%3Bd.png",
		"café.dxf":         "caf%C3%A9.dxf",
		"":                 "",
	} {
		if got := httpkit.EncodeUnreserved(in); got != want {
			t.Errorf("EncodeUnreserved(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnitEscapeQuoted(t *testing.T) {
	if got, want := httpkit.EscapeQuoted(`a"b\c`), `a\"b\\c`; got != want {
		t.Errorf("EscapeQuoted = %q, want %q", got, want)
	}
}

func TestUnitPrintableASCII(t *testing.T) {
	for in, want := range map[string]bool{
		"plan 1.png": true,
		"~":          true,
		"tab\t":      false,
		"café":       false,
		"\x7f":       false,
	} {
		if got := httpkit.PrintableASCII(in); got != want {
			t.Errorf("PrintableASCII(%q) = %v, want %v", in, got, want)
		}
	}
}
