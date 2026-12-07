package kernel_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func TestUnitPlaceString(t *testing.T) {
	for _, p := range []kernel.Place{kernel.Organisation, {Kind: kernel.PlaceSite, ID: "s"}, {Kind: kernel.PlaceFloor, ID: "a:b"}} {
		back, ok := kernel.ParsePlace(p.String())
		if !ok || back != p {
			t.Errorf("%v round-trips to %v %v", p, back, ok)
		}
	}
	for _, bad := range []string{"", "site", "site:", "room:x", "organisation:default"} {
		if _, ok := kernel.ParsePlace(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestUnitOrgOnly(t *testing.T) {
	for _, c := range kernel.Capabilities {
		want := c == kernel.IdentityManage || c == kernel.BrandingManage || c == kernel.SystemView || c == kernel.TokensOwn
		if c.OrgOnly() != want {
			t.Errorf("%s OrgOnly %v", c, c.OrgOnly())
		}
	}
}

func TestUnitTree(t *testing.T) {
	site := kernel.Place{Kind: kernel.PlaceSite, ID: "s"}
	floor := kernel.Place{Kind: kernel.PlaceFloor, ID: "f"}
	loopA := kernel.Place{Kind: kernel.PlaceBuilding, ID: "a"}
	loopB := kernel.Place{Kind: kernel.PlaceBuilding, ID: "b"}
	tree := kernel.PlaceTree{
		Parent:    map[kernel.Place]kernel.Place{site: kernel.Organisation, floor: site, loopA: loopB, loopB: loopA},
		PlanFloor: map[string]string{"p": "f"},
	}
	if c := tree.Chain(floor); len(c) != 3 || c[1] != site || c[2] != kernel.Organisation {
		t.Fatalf("chain %v", c)
	}
	unknown := kernel.Place{Kind: kernel.PlaceFloor, ID: "x"}
	if c := tree.Chain(unknown); len(c) != 2 || c[1] != kernel.Organisation {
		t.Fatalf("unknown %v", c)
	}
	if c := tree.Chain(loopA); c[len(c)-1] != kernel.Organisation || len(c) > 4 {
		t.Fatalf("cycle %v", c)
	}
	if tree.PlanPlace("p") != floor || tree.PlanPlace("loose") != kernel.Organisation {
		t.Fatal("plan places")
	}

	s := kernel.Scope{Places: []kernel.Place{floor}, Tree: tree}
	if !s.Covers(floor) || s.Covers(site) || !s.Reaches(site) || !s.Reaches(kernel.Organisation) || s.Reaches(unknown) {
		t.Fatalf("floor scope covers/reaches wrong")
	}
	all := kernel.Scope{All: true}
	if !all.Covers(unknown) || !all.Reaches(unknown) {
		t.Fatal("everywhere")
	}
}

func TestUnitGrantCurrent(t *testing.T) {
	now := time.Now()
	before, after := now.Add(-time.Second), now.Add(time.Second)
	if !(kernel.Grant{}).Current(now) || !(kernel.Grant{From: &now}).Current(now) || (kernel.Grant{Until: &now}).Current(now) ||
		(kernel.Grant{From: &after}).Current(now) || !(kernel.Grant{From: &before, Until: &after}).Current(now) {
		t.Fatal("current")
	}
}

type fakeAuthorizer struct {
	s   kernel.Scope
	err error
}

func (f fakeAuthorizer) Authorize(context.Context, kernel.Capability, kernel.Place) (kernel.Decision, error) {
	return kernel.Decision{}, f.err
}

func (f fakeAuthorizer) Scopes(context.Context, kernel.Capability) (kernel.Scope, error) {
	return f.s, f.err
}

func TestUnitScopesOf(t *testing.T) {
	ctx := context.Background()
	if s, err := kernel.ScopesOf(ctx, kernel.PlansView); err != nil || !s.All {
		t.Fatalf("no request: %+v %v", s, err)
	}
	viewer := kernel.WithPrincipal(ctx, kernel.Principal{Kind: kernel.KindUser, Capabilities: []kernel.Capability{kernel.PlansView}})
	if s, _ := kernel.ScopesOf(viewer, kernel.PlansView); !s.All {
		t.Fatal("held without an authorizer")
	}
	if s, _ := kernel.ScopesOf(viewer, kernel.PlansEdit); s.All {
		t.Fatal("not held without an authorizer")
	}
	floor := kernel.Place{Kind: kernel.PlaceFloor, ID: "f"}
	a := kernel.WithAuthorizer(viewer, fakeAuthorizer{s: kernel.Scope{Places: []kernel.Place{floor}}})
	if got, ok := kernel.AuthorizerFrom(a); !ok || got == nil {
		t.Fatal("authorizer lost")
	}
	if s, err := kernel.ScopesOf(a, kernel.PlansView); err != nil || s.All || len(s.Places) != 1 {
		t.Fatalf("from the authorizer: %+v %v", s, err)
	}
	boom := errors.New("boom")
	if _, err := kernel.ScopesOf(kernel.WithAuthorizer(ctx, fakeAuthorizer{err: boom}), kernel.PlansView); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
}
