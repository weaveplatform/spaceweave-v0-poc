package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
	wpstore "github.com/weaveplatform/spaceweave/internal/workplace/store"
)

// scoped holds caps at one place, as the identity module would decide.
type scoped struct {
	at   kernel.Place
	caps []kernel.Capability
	err  error
}

func (s scoped) Authorize(_ context.Context, c kernel.Capability, at kernel.Place) (kernel.Decision, error) {
	return kernel.Decision{Allowed: s.err == nil && at == s.at && slices.Contains(s.caps, c)}, s.err
}

func (s scoped) Scopes(context.Context, kernel.Capability) (kernel.Scope, error) {
	return kernel.Scope{Places: []kernel.Place{s.at}}, s.err
}

func (f *fixture) as(ctx context.Context, path string) (int, map[string]any) {
	f.t.Helper()
	w := f.do(httptest.NewRequest(http.MethodGet, productPrefix+path, nil).WithContext(ctx))
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// TestUnitProductScopedAccess: lists show only plans on floors the caller
// may view, and a plan says what the caller may do with it.
func TestUnitProductScopedAccess(t *testing.T) {
	f := productFixture(t)
	plan := f.draftDrawing()
	w, err := wpstore.New(t.TempDir(), wpapi.OrganisationInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	site, _ := w.CreateSite(ctx, wpapi.SiteInput{Name: "HQ", Timezone: "UTC"})
	b, _ := w.CreateBuilding(ctx, site.ID, wpapi.BuildingInput{Name: "A"})
	floor, _ := w.CreateFloor(ctx, b.ID, wpapi.FloorInput{Name: "L1", Ordinal: 1})
	other, _ := w.CreateFloor(ctx, b.ID, wpapi.FloorInput{Name: "L2", Ordinal: 2})
	if _, err := w.AssignPlan(ctx, floor.ID, 1, plan.ID, true); err != nil {
		t.Fatal(err)
	}
	f.srv.Workplace = w
	f.h = f.srv.ProductHandler()
	l1 := kernel.Place{Kind: kernel.PlaceFloor, ID: floor.ID}
	l2 := kernel.Place{Kind: kernel.PlaceFloor, ID: other.ID}
	viewer := kernel.WithPrincipal(ctx, kernel.Principal{Kind: kernel.KindUser, Capabilities: []kernel.Capability{kernel.PlansView}})

	count := func(c context.Context) int {
		code, out := f.as(c, "/floorplans")
		if code != http.StatusOK {
			t.Fatalf("list %d %v", code, out)
		}
		return len(out["plans"].([]any))
	}
	if n := count(kernel.WithAuthorizer(viewer, scoped{at: l1})); n != 1 {
		t.Fatalf("viewer of L1 sees %d", n)
	}
	if n := count(kernel.WithAuthorizer(viewer, scoped{at: l2})); n != 0 {
		t.Fatalf("viewer of L2 sees %d", n)
	}
	if code, _ := f.as(kernel.WithAuthorizer(viewer, scoped{err: errors.New("db")}), "/floorplans"); code != http.StatusServiceUnavailable {
		t.Fatalf("scopes failing: %d", code)
	}

	caps := func(c context.Context, id string) []any {
		code, out := f.as(c, "/floorplans/"+id+"/permissions")
		if code != http.StatusOK {
			t.Fatalf("permissions %d %v", code, out)
		}
		return out["capabilities"].([]any)
	}
	editor := scoped{at: l1, caps: []kernel.Capability{kernel.PlansView, kernel.PlansEdit}}
	if got := caps(kernel.WithAuthorizer(viewer, editor), plan.ID); len(got) != 2 || got[1] != "plans.edit" {
		t.Fatalf("editor of L1: %v", got)
	}
	if got := caps(kernel.WithAuthorizer(viewer, scoped{at: l2, caps: editor.caps}), plan.ID); len(got) != 0 {
		t.Fatalf("editor of L2: %v", got)
	}
	if got := caps(viewer, plan.ID); len(got) != 1 || got[0] != "plans.view" {
		t.Fatalf("without an authorizer: %v", got)
	}
	if code, _ := f.as(viewer, "/floorplans/nope/permissions"); code != http.StatusNotFound {
		t.Fatalf("unknown plan: %d", code)
	}

	f.srv.Workplace = brokenPlaces{}
	f.h = f.srv.ProductHandler()
	if code, _ := f.as(viewer, "/floorplans/"+plan.ID+"/permissions"); code != http.StatusServiceUnavailable {
		t.Fatalf("places failing: %d", code)
	}
	if code, _ := f.as(kernel.WithAuthorizer(viewer, scoped{at: l1}), "/floorplans"); code != http.StatusServiceUnavailable {
		t.Fatalf("list with places failing: %d", code)
	}
	if code, _ := f.as(kernel.WithAuthorizer(viewer, scoped{err: errors.New("db")}), "/places"); code != http.StatusServiceUnavailable {
		t.Fatalf("places with scopes failing: %d", code)
	}
}
