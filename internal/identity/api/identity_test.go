package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func TestUnitCapabilitiesAreDescribed(t *testing.T) {
	for _, c := range Capabilities {
		if c.Describe() == "" {
			t.Errorf("%s has no description", c)
		}
	}
	if Capability("fly").Describe() != "" {
		t.Error("an unknown capability is described")
	}
}

func TestUnitPrincipals(t *testing.T) {
	for p, want := range map[*Principal]string{
		{ID: "u", Kind: KindUser}: "user:u", {ID: "t", Kind: KindApplication}: "application:t", {Kind: KindAnonymous}: "anonymous",
	} {
		if p.Actor() != want {
			t.Errorf("%+v: %s", p, p.Actor())
		}
	}
	ctx := context.Background()
	if _, ok := PrincipalFrom(ctx); ok {
		t.Fatal("a principal from nowhere")
	}
	if err := Require(ctx, PlansView); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("nobody: %v", err)
	}
	viewer := WithPrincipal(ctx, Principal{Kind: KindUser, Capabilities: []Capability{PlansView}})
	if err := Require(viewer, PlansView); err != nil {
		t.Fatal(err)
	}
	if err := Require(viewer, PlansEdit); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer edits: %v", err)
	}
	anon := WithPrincipal(ctx, Principal{Kind: KindAnonymous, Capabilities: []Capability{PlansView}})
	if err := Require(anon, PlansView); err != nil {
		t.Fatalf("anonymous viewing: %v", err)
	}
}

func TestUnitErrors(t *testing.T) {
	until := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for err, target := range map[error]error{
		&LockedError{Until: until}:                                    ErrLocked,
		&ConflictError{Kind: ErrConflict, Detail: "x"}:                ErrConflict,
		&InvalidError{Kind: ErrInvalid, Problems: []string{"a", "b"}}: ErrInvalid,
		ErrSetupDone: kernel.ErrNotFound,
		ErrStale:     kernel.ErrStale,
	} {
		if !errors.Is(err, target) || err.Error() == "" {
			t.Errorf("%v is not %v", err, target)
		}
	}
	if (&LockedError{Until: until}).Error() != "identity: sign-in suspended until 2026-01-01T00:00:00Z" {
		t.Fatal((&LockedError{Until: until}).Error())
	}
}
