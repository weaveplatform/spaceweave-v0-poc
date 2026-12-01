package kernel

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestUnitMarkedErrorsMatchTheirKind(t *testing.T) {
	gone := Mark(ErrNotFound, "places: not found")
	if !errors.Is(gone, ErrNotFound) || errors.Is(gone, ErrStale) || gone.Error() != "places: not found" {
		t.Fatal(gone)
	}
	inUse := Mark(ErrConflict, "places: in use")
	c := &Conflict{Kind: inUse, Detail: "HQ has 1 building"}
	if !errors.Is(c, ErrConflict) || !errors.Is(c, inUse) || c.Error() != "places: in use: HQ has 1 building" {
		t.Fatal(c)
	}
	if (&Conflict{Detail: "x"}).Error() != "conflict: x" {
		t.Fatal("plain conflict")
	}
	bad := Mark(ErrInvalid, "places: invalid")
	i := &Invalid{Kind: bad, Problems: []string{"a", "b"}}
	if !errors.Is(i, ErrInvalid) || !errors.Is(i, bad) || errors.Is(i, ErrConflict) || i.Error() != "places: invalid: a; b" {
		t.Fatal(i)
	}
	if (&Invalid{Problems: []string{"a"}}).Error() != "invalid: a" {
		t.Fatal("plain invalid")
	}
}

func TestUnitPrincipal(t *testing.T) {
	ctx := context.Background()
	if _, ok := PrincipalFrom(ctx); ok || !errors.Is(Require(ctx, PlansView), ErrUnauthenticated) {
		t.Fatal("no principal")
	}
	anon := Principal{Kind: KindAnonymous, Capabilities: []Capability{PlansView}}
	ctx = WithPrincipal(ctx, anon)
	if Require(ctx, PlansView) != nil || !errors.Is(Require(ctx, PlansEdit), ErrUnauthenticated) || anon.Actor() != "anonymous" {
		t.Fatal("anonymous")
	}
	user := Principal{ID: "u1", Kind: KindUser, Capabilities: []Capability{PlansView}}
	err := Require(WithPrincipal(ctx, user), PlansEdit)
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "plans.edit") || user.Actor() != "user:u1" {
		t.Fatal(err)
	}
	if (Principal{ID: "a1", Kind: KindApplication}).Actor() != "application:a1" {
		t.Fatal("application actor")
	}
	for _, c := range Capabilities {
		if c.Describe() == "" {
			t.Errorf("%s has no description", c)
		}
	}
}

func TestUnitSlugAndClamp(t *testing.T) {
	for name, want := range map[string]string{
		"London HQ":               "london-hq",
		"  --Café & Bar--  ":      "caf-bar",
		"!!!":                     "fallback",
		strings.Repeat("ab ", 30): strings.Repeat("ab-", 13) + "a",
	} {
		if got := Slug(name, "fallback"); got != want || len(got) > MaxSlug {
			t.Errorf("Slug(%q) = %q, want %q", name, got, want)
		}
	}
	if Clamp(0, 50, 200) != 50 || Clamp(-1, 50, 200) != 50 || Clamp(10, 50, 200) != 10 || Clamp(999, 50, 200) != 200 {
		t.Fatal("clamp")
	}
}
