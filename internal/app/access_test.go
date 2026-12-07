package app

import (
	"net/http/httptest"
	"testing"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// TestUnitRuleTargets: each route names the place or plan its capability
// must be held at, so a role held at one site reaches that site's routes
// and no others.
func TestUnitRuleTargets(t *testing.T) {
	org := kernel.Organisation
	site := kernel.Place{Kind: kernel.PlaceSite, ID: "s1"}
	building := kernel.Place{Kind: kernel.PlaceBuilding, ID: "b1"}
	floor := kernel.Place{Kind: kernel.PlaceFloor, ID: "f1"}
	type want struct {
		c     idapi.Capability
		place *kernel.Place
		plan  string
	}
	for _, c := range []struct {
		method, path string
		want         want
	}{
		{"GET", "/api/v1/floorplans", want{c: idapi.PlansView}},
		{"POST", "/api/v1/floorplans", want{c: idapi.PlansEdit, place: &org}},
		{"GET", "/api/v1/floorplans/p1", want{c: idapi.PlansView, plan: "p1"}},
		{"GET", "/api/v1/floorplans/p1/artifacts/model", want{c: idapi.PlansView, plan: "p1"}},
		{"POST", "/api/v1/floorplans/p1/approve", want{c: idapi.PlansReview, plan: "p1"}},
		{"POST", "/api/v1/floorplans/p1/reject", want{c: idapi.PlansReview, plan: "p1"}},
		{"DELETE", "/api/v1/floorplans/p1", want{c: idapi.PlansEdit, plan: "p1"}},
		{"POST", "/api/plans", want{c: idapi.PlansEdit, place: &org}},
		{"POST", "/api/plans/p2/approve", want{c: idapi.PlansReview, plan: "p2"}},
		{"GET", "/generated/p3/plan.json", want{c: idapi.PlansView, plan: "p3"}},
		{"GET", "/generated/catalog.json", want{c: idapi.PlansView, place: &org}},
		{"GET", "/operator/v1/places", want{c: idapi.PlacesManage}},
		{"PUT", "/operator/v1/organisation", want{c: idapi.PlacesManage, place: &org}},
		{"POST", "/operator/v1/sites", want{c: idapi.PlacesManage, place: &org}},
		{"PUT", "/operator/v1/sites/s1", want{c: idapi.PlacesManage, place: &site}},
		{"POST", "/operator/v1/sites/s1/buildings", want{c: idapi.PlacesManage, place: &site}},
		{"POST", "/operator/v1/buildings/b1/floors", want{c: idapi.PlacesManage, place: &building}},
		{"PUT", "/operator/v1/floors/f1/plans/p1", want{c: idapi.PlacesManage, place: &floor}},
		{"GET", "/operator/v1/role-assignments", want{c: idapi.IdentityManage}},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		got := access(r, c.path)
		if got.Need != idhttp.Holds || got.Capability != c.want.c || got.Plan != c.want.plan ||
			(got.Place == nil) != (c.want.place == nil) || got.Place != nil && *got.Place != *c.want.place {
			t.Errorf("%s %s: %+v (place %v)", c.method, c.path, got, got.Place)
		}
	}
	if segment("/a", 3) != "" || segment("/a/b", 1) != "b" {
		t.Fatal("segment")
	}
}
