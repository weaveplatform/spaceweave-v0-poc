package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnitDemo(t *testing.T) {
	e := newEnv(t, tracer)
	seed := filepath.Join("..", "..", "..", "demo", "acme-b.yaml")
	for range 2 { // a second run reuses the first's places, plans and people
		if code := e.run("demo", seed); code != 0 {
			t.Fatalf("demo: %d %s", code, e.stderr)
		}
		if out := e.stdout.String(); !strings.Contains(out, "priya@acme.example  london-facilities group") || strings.Contains(out, "demo-") {
			t.Fatalf("output %q", out)
		}
	}
	ps := e.plans()
	if len(ps) != 3 {
		t.Fatalf("plans %+v", ps)
	}
	approved := 0
	for _, p := range ps {
		if p.Status == "approved" {
			approved++
		}
	}
	if approved != 2 {
		t.Fatalf("approved %d of %+v", approved, ps)
	}

	bad := filepath.Join(e.dir, "bad.yaml")
	for content, want := range map[string]int{
		"people: []\nextra: 1\n": 2,
		"people: []\n":           2,
		"people:\n  - name: X\n    email: x@example.com\n    password: short\n": 1,
	} {
		if err := os.WriteFile(bad, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if code := e.run("demo", bad); code != want {
			t.Errorf("%q: %d %s", content, code, e.stderr)
		}
	}
	if code := e.run("demo", filepath.Join(e.dir, "missing.yaml")); code != 1 {
		t.Errorf("missing seed: %d", code)
	}
}
