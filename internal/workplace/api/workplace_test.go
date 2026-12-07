package api

import (
	"errors"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func TestUnitTreeNestsAndSorts(t *testing.T) {
	p := Places{
		Organisation: Organisation{ID: OrganisationID, Name: "Acme", Version: 1},
		Sites:        []Site{{ID: "s2", SiteInput: SiteInput{Name: "north"}}, {ID: "s1", SiteInput: SiteInput{Name: "HQ"}}},
		Buildings: []Building{
			{ID: "b2", SiteID: "s1", BuildingInput: BuildingInput{Name: "Tower B"}},
			{ID: "b1", SiteID: "s1", BuildingInput: BuildingInput{Name: "tower a"}},
		},
		Floors: []Floor{
			{ID: "f2", BuildingID: "b1", FloorInput: FloorInput{Name: "L2", Ordinal: 2}, Plans: []PlanRef{{ID: "p1"}}},
			{ID: "f0", BuildingID: "b1", FloorInput: FloorInput{Name: "B1", Ordinal: -1}},
			{ID: "f9", BuildingID: "b2", FloorInput: FloorInput{Name: "L1", Ordinal: 1}},
		},
	}
	tree := p.Tree()
	if len(tree.Sites) != 2 || tree.Sites[0].ID != "s1" || tree.Sites[1].ID != "s2" {
		t.Fatalf("sites: %+v", tree.Sites)
	}
	hq := tree.Sites[0]
	if len(hq.Buildings) != 2 || hq.Buildings[0].ID != "b1" || len(tree.Sites[1].Buildings) != 0 {
		t.Fatalf("buildings: %+v", hq.Buildings)
	}
	if fl := hq.Buildings[0].Floors; len(fl) != 2 || fl[0].ID != "f0" || fl[1].ID != "f2" {
		t.Fatalf("floors: %+v", fl)
	}
	if _, ok := p.Site("s2"); !ok {
		t.Fatal("Site")
	}
	if _, ok := p.Building("nope"); ok {
		t.Fatal("Building")
	}
	if f, ok := p.FloorOf("p1"); !ok || f.ID != "f2" {
		t.Fatal("FloorOf")
	}
	if f, ok := p.Floor("f9"); !ok || f.Name != "L1" {
		t.Fatal("Floor")
	}
}

func TestUnitErrors(t *testing.T) {
	var err error = &ConflictError{Kind: ErrInUse, Detail: "HQ has 1 building"}
	if !errors.Is(err, ErrInUse) || errors.Is(err, ErrAssigned) || err.Error() != "workplace: in use: HQ has 1 building" {
		t.Fatal(err)
	}
	err = &InvalidError{Kind: ErrInvalid, Problems: []string{"a", "b"}}
	if !errors.Is(err, ErrInvalid) || err.Error() != "workplace: invalid: a; b" {
		t.Fatal(err)
	}
}

func TestUnitKernelAndWithin(t *testing.T) {
	p := Places{
		Sites:     []Site{{ID: "lon"}, {ID: "man"}},
		Buildings: []Building{{ID: "b1", SiteID: "lon"}, {ID: "m1", SiteID: "man"}},
		Floors: []Floor{
			{ID: "l3", BuildingID: "b1", Plans: []PlanRef{{ID: "p1"}}},
			{ID: "g", BuildingID: "b1"},
			{ID: "mg", BuildingID: "m1"},
		},
	}
	tree := p.Kernel()
	l3 := kernel.Place{Kind: kernel.PlaceFloor, ID: "l3"}
	if c := tree.Chain(l3); len(c) != 4 || c[3] != kernel.Organisation || tree.PlanPlace("p1") != l3 {
		t.Fatalf("chain %v, p1 on %v", c, tree.PlanPlace("p1"))
	}
	if got := p.Within(kernel.Scope{All: true}); len(got.Floors) != 3 {
		t.Fatalf("everywhere: %+v", got)
	}
	got := p.Within(kernel.Scope{Places: []kernel.Place{l3}})
	if len(got.Sites) != 1 || got.Sites[0].ID != "lon" || len(got.Buildings) != 1 || len(got.Floors) != 1 || got.Floors[0].ID != "l3" {
		t.Fatalf("one floor: %+v", got)
	}
	got = p.Within(kernel.Scope{Places: []kernel.Place{{Kind: kernel.PlaceSite, ID: "man"}}})
	if len(got.Sites) != 1 || got.Sites[0].ID != "man" || len(got.Floors) != 1 || got.Floors[0].ID != "mg" {
		t.Fatalf("one site: %+v", got)
	}
	if got := p.Within(kernel.Scope{}); len(got.Sites)+len(got.Buildings)+len(got.Floors) != 0 {
		t.Fatalf("nowhere: %+v", got)
	}
}
