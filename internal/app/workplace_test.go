package app

import (
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/app/config"
)

func TestUnitOpenWorkplace(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	c.Organisation.Name = "Acme"
	s, err := OpenWorkplace(c)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.Places(t.Context()); err != nil || p.Organisation.Name != "Acme" {
		t.Fatalf("%+v %v", p, err)
	}
	c.Organisation.Name = "two\nlines"
	if _, err := OpenWorkplace(c); err == nil || !strings.HasPrefix(err.Error(), "workplace: organisation") {
		t.Fatal(err)
	}
}
