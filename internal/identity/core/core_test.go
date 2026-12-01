package core

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

func TestUnitBuiltInRoles(t *testing.T) {
	roles := BuiltInRoles()
	if got := Effective(roles); len(got) != len(api.Capabilities) {
		t.Fatalf("administrator grants %v", got)
	}
	if got := Effective(roles[1:]); len(got) != 4 || got[0] != api.PlansView || got[3] != api.TokensOwn {
		t.Fatalf("editor and viewer grant %v", got)
	}
	if got := Effective(nil); got == nil || len(got) != 0 {
		t.Fatalf("no roles grant %v", got)
	}
}

func TestUnitCheckUser(t *testing.T) {
	roles := BuiltInRoles()
	for name, tc := range map[string]struct {
		in   api.UserInput
		want string
	}{
		"ok":          {api.UserInput{Email: " Ada@Example.com ", Name: "Ada", Roles: []string{"viewer"}}, ""},
		"no name":     {api.UserInput{Email: "a@example.com"}, "name is required"},
		"spaces":      {api.UserInput{Email: "a@example.com", Name: " Ada"}, "start or end"},
		"long":        {api.UserInput{Email: "a@example.com", Name: strings.Repeat("a", 81)}, "at most 80"},
		"two lines":   {api.UserInput{Email: "a@example.com", Name: "a\tb"}, "one line"},
		"no email":    {api.UserInput{Name: "A"}, "email is required"},
		"no domain":   {api.UserInput{Email: "a@localhost", Name: "A"}, "an address"},
		"display":     {api.UserInput{Email: "Ada <a@example.com>", Name: "A"}, "an address"},
		"dot domain":  {api.UserInput{Email: "a@example.", Name: "A"}, "an address"},
		"unparseable": {api.UserInput{Email: "a@@example.com", Name: "A"}, "an address"},
		"long email":  {api.UserInput{Email: strings.Repeat("a", 250) + "@example.com", Name: "A"}, "an address"},
		"twice":       {api.UserInput{Email: "a@example.com", Name: "A", Roles: []string{"viewer", "viewer"}}, "listed twice"},
		"no role":     {api.UserInput{Email: "a@example.com", Name: "A", Roles: []string{"wizard"}}, "does not exist"},
	} {
		p := strings.Join(CheckUser(tc.in, roles), "; ")
		if tc.want == "" && p != "" || tc.want != "" && !strings.Contains(p, tc.want) {
			t.Errorf("%s: %q", name, p)
		}
	}
}

func TestUnitCheckPassword(t *testing.T) {
	for pw, want := range map[string]string{
		"twelve chars": "", "short": "at least 12", strings.Repeat("x", 257): "at most 256",
		"ADA@EXAMPLE.COM": "email address",
	} {
		p := strings.Join(CheckPassword(pw, "ada@example.com"), "")
		if want == "" && p != "" || want != "" && !strings.Contains(p, want) {
			t.Errorf("%q: %q", pw, p)
		}
	}
}

func TestUnitCheckRoleTokenAndSettings(t *testing.T) {
	if p := CheckRole(api.RoleInput{Name: "Editor", Capabilities: []api.Capability{api.PlansView}}, BuiltInRoles()); len(p) != 1 {
		t.Errorf("same name as a built-in: %v", p)
	}
	if p := CheckToken(api.TokenInput{Name: "x", ExpiresIn: -time.Hour}, api.TokenPersonal); len(p) != 1 {
		t.Errorf("negative lifetime: %v", p)
	}
	if p := CheckToken(api.TokenInput{Name: "x", Capabilities: []api.Capability{api.PlansView}}, api.TokenApplication); len(p) != 0 {
		t.Errorf("application: %v", p)
	}
	if p := CheckSettings(DefaultSettings()); len(p) != 0 {
		t.Errorf("defaults: %v", p)
	}
}

func TestUnitSecrets(t *testing.T) {
	s, err := NewSecret(strings.NewReader(strings.Repeat("\x00", 20)), PrefixPersonal)
	if err != nil || s != "swp_"+strings.Repeat("a", 32) {
		t.Fatalf("secret %q %v", s, err)
	}
	if _, err := NewSecret(iotest.ErrReader(errors.New("x")), ""); err == nil {
		t.Fatal("secret without randomness")
	}
	c, err := NewCode(strings.NewReader(strings.Repeat("\xff", 13)))
	if err != nil || c != "77777-77777-77777-77777" {
		t.Fatalf("code %q %v", c, err)
	}
	if _, err := NewCode(iotest.ErrReader(errors.New("x"))); err == nil {
		t.Fatal("code without randomness")
	}
	for in, want := range map[string]string{
		"abcde fghij-klmno pqrst": "ABCDE-FGHIJ-KLMNO-PQRST", "short": "SHORT", "": "",
	} {
		if got := NormaliseCode(in); got != want {
			t.Errorf("NormaliseCode(%q) = %q", in, got)
		}
	}
	if d := Digest("x"); len(d) != 64 || d == Digest("y") {
		t.Fatalf("digest %q", d)
	}
	if Hint("swp_abcdefgh") != "swp_abcd" || Hint("short") != "short" {
		t.Fatal("hint")
	}
	for s, want := range map[string]api.TokenKind{"swp_x": api.TokenPersonal, "swa_x": api.TokenApplication, "sws_x": ""} {
		if got, ok := TokenKindOf(s); got != want || ok != (want != "") {
			t.Errorf("%s: %v %v", s, got, ok)
		}
	}
}

func TestUnitLockout(t *testing.T) {
	for n, want := range map[int]time.Duration{
		0: 0, 9: 0, 10: time.Minute, 11: 2 * time.Minute, 13: 8 * time.Minute, 16: time.Hour, 100: time.Hour,
	} {
		if got := LockFor(n); got != want {
			t.Errorf("LockFor(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestUnitSessionEnds(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := DefaultSettings()
	if got := SessionEnds(start, start, s); !got.Equal(start.Add(8 * time.Hour)) {
		t.Fatalf("idle end %v", got)
	}
	late := start.Add(7*24*time.Hour - time.Hour)
	if got := SessionEnds(start, late, s); !got.Equal(start.Add(7 * 24 * time.Hour)) {
		t.Fatalf("absolute end %v", got)
	}
}

func TestUnitSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Plan reviewer": "plan-reviewer", "  --Ünïcode!! Role--": "n-code-role", "!!!": "role",
		strings.Repeat("ab ", 30): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-a",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q", in, got)
		}
	}
}
