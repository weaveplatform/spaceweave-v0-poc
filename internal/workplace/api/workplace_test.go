package api

import (
	"errors"
	"testing"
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
