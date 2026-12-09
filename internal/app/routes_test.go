package app

import (
	"net/http/httptest"
	"testing"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// TestUnitRouteActions: each route is the action the catalogue says, on
// the resource its path names, so a policy written against the actions
// reference means what it says.
func TestUnitRouteActions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path string
		want         idhttp.Rule
	}{
		{"GET", "/healthz", anyone},
		{"GET", "/api/v1/branding/theme.css", anyone},
		{"GET", "/api/v1/actions", signedIn},
		{"POST", "/api/v1/policy-simulator", acts(kernel.SimulatePolicy)},
		{"GET", "/api/v1/floorplans", acts(kernel.ListFloorPlans)},
		{"POST", "/api/v1/floorplans", actsOn(kernel.UploadFloorPlan, allPlans)},
		{"GET", "/api/v1/floorplans/p1/permissions", actsOnPlan(kernel.GetFloorPlan, "p1")},
		{"POST", "/api/v1/floorplans/p1/approve", actsOnPlan(kernel.ApproveFloorPlan, "p1")},
		{"POST", "/api/v1/floorplans/p1/reject", actsOnPlan(kernel.RejectFloorPlan, "p1")},
		{"POST", "/api/v1/floorplans/p1/retry", actsOnPlan(kernel.RetraceFloorPlan, "p1")},
		{"DELETE", "/api/v1/floorplans/p1", actsOnPlan(kernel.DeleteFloorPlan, "p1")},
		{"PUT", "/api/v1/floorplans/p1/edit", actsOnPlan(kernel.UpdateFloorPlan, "p1")},
		{"PUT", "/api/v1/layer-profiles/x", acts(kernel.UpdateFloorPlan)},
		{"GET", "/api/v1/places", acts(kernel.ListFloorPlans)},
		{"GET", "/api/plans/p1", actsOnPlan(kernel.GetFloorPlan, "p1")},
		{"POST", "/api/plans", actsOn(kernel.UploadFloorPlan, allPlans)},
		{"PUT", "/api/profiles/x", acts(kernel.UpdateFloorPlan)},
		{"GET", "/api/profiles/x", acts(kernel.ListFloorPlans)},
		{"GET", "/login.html", anyone},
		{"GET", "/admin.html", page(signedIn)},
		{"GET", "/generated/p1/plan.json", page(actsOnPlan(kernel.GetFloorPlan, "p1"))},
		{"GET", "/generated/catalog.json", page(actsOn(kernel.ListFloorPlans, allPlans))},
		{"GET", "/", page(acts(kernel.ListFloorPlans))},
		{"GET", "/operator/v1/runtime", actsOn(kernel.GetRuntimeDiagnostics, kernel.RuntimeSRN)},
		{"GET", "/operator/v1/runtime/resources", actsOn(kernel.GetRuntimeDiagnostics, kernel.RuntimeSRN)},
		{"PUT", "/operator/v1/branding", actsOn(kernel.UpdateBranding, kernel.BrandSRN)},
		{"GET", "/operator/v1/places", acts(kernel.ListSites)},
		{"PUT", "/operator/v1/organisation", actsOn(kernel.UpdateOrganisation, kernel.OrganisationSRN)},
		{"POST", "/operator/v1/sites", actsOn(kernel.CreateSite, kernel.OrganisationSRN)},
		{"PUT", "/operator/v1/sites/s1", actsAt(kernel.UpdateSite, kernel.PlaceSite, "s1")},
		{"DELETE", "/operator/v1/buildings/b1", actsAt(kernel.DeleteBuilding, kernel.PlaceBuilding, "b1")},
		{"POST", "/operator/v1/buildings/b1/floors", actsAt(kernel.CreateFloor, kernel.PlaceBuilding, "b1")},
		{"PUT", "/operator/v1/floors/f1/plans/p1", actsAt(kernel.AssignFloorPlan, kernel.PlaceFloor, "f1")},
		{"DELETE", "/operator/v1/floors/f1/plans/p1", actsAt(kernel.UnassignFloorPlan, kernel.PlaceFloor, "f1")},
		{"GET", "/operator/v1/policies", anyOf("identity")},
	} {
		got := access(httptest.NewRequest(c.method, c.path, nil), c.path)
		if got.Need != c.want.Need || got.Action != c.want.Action || got.Service != c.want.Service || got.Plan != c.want.Plan ||
			got.SRN != c.want.SRN || got.Page != c.want.Page || (got.Place == nil) != (c.want.Place == nil) ||
			got.Place != nil && *got.Place != *c.want.Place {
			t.Errorf("%s %s: %+v, want %+v", c.method, c.path, got, c.want)
		}
	}
	if segment("/a", 3) != "" {
		t.Error("segment past the end")
	}
}
