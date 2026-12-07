package kernel_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func TestUnitMatchSRN(t *testing.T) {
	t.Parallel()
	const plan = "srn:spaceweave:floorplans::site/lon/building/b1/floor/l3/plan/p1"
	for _, c := range []struct {
		pattern string
		want    bool
	}{
		{"*", true},
		{plan, true},
		{"srn:spaceweave:floorplans::site/lon/*", true},
		{"srn:spaceweave:*::site/lon/*", true},
		{"srn:spaceweave:*::site/lon/building/b1/floor/l3/*", true},
		{"srn:spaceweave:*::site/lon/building/b1/floor/g/*", false},
		{"srn:spaceweave:floorplans::site/LON/*", false}, // case matters, as in ARNs
		{"srn:spaceweave:floorplans::site/lon", false},
		{"srn:spaceweave:*:*:*plan/p1", true},
		{"srn:spaceweave:floorplans::site/*/plan/p2", false},
		{"*plan/p1**", true},
	} {
		if got := kernel.MatchSRN(c.pattern, plan); got != c.want {
			t.Errorf("%s: %v", c.pattern, got)
		}
	}
}

func TestUnitPlaceTreeSRNs(t *testing.T) {
	t.Parallel()
	site, building, floor := kernel.Place{Kind: kernel.PlaceSite, ID: "lon"}, kernel.Place{Kind: kernel.PlaceBuilding, ID: "b1"},
		kernel.Place{Kind: kernel.PlaceFloor, ID: "l3"}
	tree := kernel.PlaceTree{
		Parent: map[kernel.Place]kernel.Place{
			site:                                 kernel.Organisation,
			building:                             site,
			floor:                                building,
			{Kind: kernel.PlaceSite, ID: "loop"}: {Kind: kernel.PlaceSite, ID: "loop"},
		},
		PlanFloor: map[string]string{"p1": "l3"},
	}
	if got := tree.PlaceSRN(floor); got != "srn:spaceweave:places::site/lon/building/b1/floor/l3" {
		t.Errorf("floor %s", got)
	}
	if tree.PlaceSRN(kernel.Organisation) != kernel.OrganisationSRN {
		t.Error("organisation")
	}
	if got := tree.PlanSRN("p1"); got != "srn:spaceweave:floorplans::site/lon/building/b1/floor/l3/plan/p1" {
		t.Errorf("plan %s", got)
	}
	if got := tree.PlanSRN("p9"); got != "srn:spaceweave:floorplans::plan/p9" {
		t.Errorf("loose plan %s", got)
	}
	if got := tree.Chain(kernel.Place{Kind: kernel.PlaceSite, ID: "loop"}); len(got) != 2 || got[1] != kernel.Organisation {
		t.Errorf("cycle %v", got)
	}
	if got := tree.Chain(kernel.Place{Kind: kernel.PlaceFloor, ID: "unknown"}); len(got) != 2 {
		t.Errorf("unknown %v", got)
	}
	svc, account, res, ok := tree.PlanSRN("p1").Parts()
	if !ok || svc != "floorplans" || account != "" || res != "site/lon/building/b1/floor/l3/plan/p1" || tree.PlanSRN("p1").Service() != "floorplans" {
		t.Errorf("parts %s %s %s %v", svc, account, res, ok)
	}
	if _, _, _, ok := kernel.SRN("arn:aws:s3:::x").Parts(); ok {
		t.Error("an ARN parsed")
	}
	lon := tree.PlaceSRN(site)
	for s, want := range map[kernel.SRN]bool{
		tree.PlanSRN("p1"): true, lon: true, "srn:spaceweave:places::site/lonx": false, "bad": false,
	} {
		if kernel.TargetMatches(lon, s) != want {
			t.Errorf("target %s", s)
		}
	}
	if !kernel.TargetMatches(kernel.OrganisationSRN, "anything") {
		t.Error("organisation covers everything")
	}
	if kernel.IdentitySRN(kernel.ResSettings, "") != kernel.SettingsSRN || kernel.ManagedPolicySRN("X") != "srn:spaceweave:identity:spaceweave:policy/X" {
		t.Error("identity srns")
	}
}

func TestUnitCatalogue(t *testing.T) {
	t.Parallel()
	seen := map[kernel.Action]bool{}
	for _, d := range kernel.Catalogue {
		if seen[d.Action] || d.Description == "" || len(d.Resources) == 0 {
			t.Errorf("%+v", d)
		}
		seen[d.Action] = true
	}
	if !slices.Equal(kernel.Services(), []string{"floorplans", "places", "identity", "branding", "system", "events"}) {
		t.Errorf("services %v", kernel.Services())
	}
	if !kernel.Known(kernel.GetFloorPlan) || kernel.Known("floorplans:Nope") {
		t.Error("known")
	}
	if got := kernel.ExpandActions([]string{"floorplans:Get*", "places:GetSite"}); !slices.Equal(got, []kernel.Action{kernel.GetFloorPlan, kernel.GetSite}) {
		t.Errorf("expand %v", got)
	}
	if len(kernel.ExpandActions([]string{"*"})) != len(kernel.Catalogue) || len(kernel.ExpandActions([]string{"[bad"})) != 0 {
		t.Error("expand all")
	}
}

type fakeAuthorizer struct {
	allow func(kernel.SRN) bool
	err   error
}

func (f fakeAuthorizer) Authorize(_ context.Context, _ kernel.Action, s kernel.SRN) (kernel.Decision, error) {
	if f.allow(s) {
		return kernel.Decision{Outcome: kernel.Allowed}, f.err
	}
	return kernel.Decision{Outcome: kernel.ImplicitDeny}, f.err
}

func (f fakeAuthorizer) Places(context.Context) (kernel.PlaceTree, error) {
	return kernel.PlaceTree{}, f.err
}

func TestUnitFilterAndPrincipal(t *testing.T) {
	t.Parallel()
	srnOf := func(t kernel.PlaceTree, id string) kernel.SRN { return t.PlanSRN(id) }
	items := []string{"a", "b"}
	if got, err := kernel.Filter(t.Context(), kernel.GetFloorPlan, items, srnOf); err != nil || len(got) != 2 {
		t.Errorf("unfiltered %v %v", got, err)
	}
	ctx := kernel.WithAuthorizer(t.Context(), fakeAuthorizer{allow: func(s kernel.SRN) bool { return s == "srn:spaceweave:floorplans::plan/b" }})
	if got, err := kernel.Filter(ctx, kernel.GetFloorPlan, items, srnOf); err != nil || !slices.Equal(got, []string{"b"}) {
		t.Errorf("filtered %v %v", got, err)
	}
	boom := errors.New("boom")
	if _, err := kernel.Filter(kernel.WithAuthorizer(t.Context(), fakeAuthorizer{allow: func(kernel.SRN) bool { return true }, err: boom}),
		kernel.GetFloorPlan, items, srnOf); !errors.Is(err, boom) {
		t.Errorf("error %v", err)
	}
	if !(kernel.Decision{Outcome: kernel.Allowed}).Allowed() {
		t.Error("allowed")
	}
	for _, c := range []struct {
		p    kernel.Principal
		want kernel.SRN
	}{
		{kernel.Principal{ID: "u", Kind: kernel.KindUser}, "srn:spaceweave:identity::user/u"},
		{kernel.Principal{ID: "t", Kind: kernel.KindApplication}, "srn:spaceweave:identity::token/t"},
		{kernel.Principal{Kind: kernel.KindAnonymous}, "srn:spaceweave:identity::anonymous"},
	} {
		if c.p.SRN() != c.want {
			t.Errorf("%v: %s", c.p, c.p.SRN())
		}
	}
	if !(kernel.Principal{Actions: []kernel.Action{kernel.GetFloorPlan}}).May(kernel.GetFloorPlan) {
		t.Error("may")
	}
	if kernel.Action("floorplans:GetFloorPlan").Service() != "floorplans" {
		t.Error("service")
	}
}

func TestUnitParseDocument(t *testing.T) {
	t.Parallel()
	d, err := kernel.ParseDocument(`{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"*","Resource":["*"],"Condition":{"Bool":{"sw:SecureTransport":true}}}]}`)
	if err != nil || d.Statement[0].Action[0] != "*" || d.Statement[0].Condition["Bool"]["sw:SecureTransport"][0] != "true" {
		t.Fatalf("%+v %v", d, err)
	}
	var l kernel.StringList
	if err := l.UnmarshalJSON([]byte(`{`)); err == nil {
		t.Error("bad JSON")
	}
	if err := l.UnmarshalJSON([]byte(`{}`)); err == nil {
		t.Error("object")
	}
}
