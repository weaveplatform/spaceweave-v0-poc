package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type onlySRN struct {
	allow string
	err   error
}

func (o onlySRN) Authorize(_ context.Context, _ kernel.Action, s kernel.SRN) (kernel.Decision, error) {
	if strings.HasPrefix(string(s), o.allow) {
		return kernel.Decision{Outcome: kernel.Allowed}, o.err
	}
	return kernel.Decision{Outcome: kernel.ImplicitDeny}, o.err
}

func (o onlySRN) Places(context.Context) (kernel.PlaceTree, error) { return kernel.PlaceTree{}, nil }

func TestUnitVisibleKeepsAncestors(t *testing.T) {
	p := Places{
		Organisation: Organisation{ID: OrganisationID},
		Sites:        []Site{{ID: "lon"}, {ID: "man"}},
		Buildings:    []Building{{ID: "b1", SiteID: "lon"}, {ID: "m1", SiteID: "man"}},
		Floors: []Floor{
			{ID: "l3", BuildingID: "b1", Plans: []PlanRef{{ID: "p1"}}},
			{ID: "g", BuildingID: "b1"},
			{ID: "mg", BuildingID: "m1"},
		},
	}
	all, err := p.Visible(t.Context(), nil)
	if err != nil || len(all.Floors) != 3 || all.Organisation.SRN != kernel.OrganisationSRN ||
		all.Floors[0].SRN != "srn:spaceweave:places::site/lon/building/b1/floor/l3" || p.Floors[0].SRN != "" {
		t.Fatalf("unfiltered %+v %v", all, err)
	}
	if p.Kernel().PlanFloor["p1"] != "l3" {
		t.Fatal("plan floor")
	}
	ctx := kernel.WithAuthorizer(t.Context(), onlySRN{allow: "srn:spaceweave:places::site/lon/building/b1/floor/l3"})
	got, err := p.Visible(ctx, nil)
	if err != nil || len(got.Sites) != 1 || got.Sites[0].ID != "lon" || len(got.Buildings) != 1 || len(got.Floors) != 1 ||
		got.Sites[0].SRN != "srn:spaceweave:places::site/lon" {
		t.Fatalf("filtered %+v %v", got, err)
	}
	got, err = p.Visible(ctx, func(pl kernel.Place) bool { return pl.ID == "mg" })
	if err != nil || len(got.Sites) != 2 || len(got.Floors) != 2 {
		t.Fatalf("also %+v %v", got, err)
	}
	boom := errors.New("boom")
	if _, err := p.Visible(kernel.WithAuthorizer(t.Context(), onlySRN{err: boom}), nil); !errors.Is(err, boom) {
		t.Fatalf("error %v", err)
	}
}
