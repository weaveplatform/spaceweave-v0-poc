package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
	transport "github.com/weaveplatform/spaceweave/internal/transport/gen/api"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
	wpstore "github.com/weaveplatform/spaceweave/internal/workplace/store"
)

// places gets /places, checking the reply against the published schema.
func (f *fixture) places() (int, transport.Places) {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodGet, productPrefix+"/places", nil)
	w := f.do(request)
	spec, err := transport.GetSpec()
	if err != nil {
		f.t.Fatal(err)
	}
	item := spec.Paths.Value("/places")
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: request,
			Route:   &routers.Route{Spec: spec, Path: "/places", PathItem: item, Method: http.MethodGet, Operation: item.Get},
		},
		Status: w.Code, Header: w.Header(),
	}
	if err := openapi3filter.ValidateResponse(f.t.Context(), input.SetBodyBytes(w.Body.Bytes())); err != nil {
		f.t.Fatalf("/places violates the published schema: %s: %v", w.Body.String(), err)
	}
	var out transport.Places
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			f.t.Fatal(err)
		}
	}
	return w.Code, out
}

func TestUnitProductPlaces(t *testing.T) {
	f := productFixture(t)
	if code, _ := f.places(); code != http.StatusNotFound {
		t.Fatalf("without a workplace: %d", code)
	}

	ctx := context.Background()
	w, err := wpstore.New(t.TempDir(), wpapi.OrganisationInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Workplace = w
	f.h = f.srv.ProductHandler()
	site, _ := w.CreateSite(ctx, wpapi.SiteInput{Name: "HQ", Timezone: "UTC"})
	b, _ := w.CreateBuilding(ctx, site.ID, wpapi.BuildingInput{Name: "A"})
	floor, _ := w.CreateFloor(ctx, b.ID, wpapi.FloorInput{Name: "L1", Ordinal: 1})
	old := f.draftDrawing()
	if _, err := w.AssignPlan(ctx, floor.ID, 1, old.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AssignPlan(ctx, floor.ID, 2, "removed-plan", false); err != nil {
		t.Fatal(err)
	}

	// A draft current plan is not shown, nor is any history.
	code, p := f.places()
	floors := p.Sites[0].Buildings
	if code != 200 || p.Organisation.Name != "Acme" || len(p.Sites) != 1 || floors == nil {
		t.Fatalf("%d %+v", code, p)
	}
	l1 := (*floors)[0].Floors
	if l1 == nil || (*l1)[0].Current != nil || len((*l1)[0].Plans) != 0 {
		t.Fatalf("draft shown: %+v", (*l1)[0])
	}

	if _, _, err := f.store.Review(old.ID, catalog.Approve, ""); err != nil {
		t.Fatal(err)
	}
	_, p = f.places()
	got := (*(*p.Sites[0].Buildings)[0].Floors)[0]
	if got.Current == nil || *got.Current != old.ID || len(got.Plans) != 1 || got.Plans[0].Id != old.ID {
		t.Fatalf("approved current plan hidden: %+v", got)
	}
}

type brokenPlaces struct{}

func (brokenPlaces) Places(context.Context) (wpapi.Places, error) {
	return wpapi.Places{}, errors.New("/private/.workplace.json: permission denied")
}

func TestUnitProductPlacesUnavailable(t *testing.T) {
	f := productFixture(t)
	f.srv.Workplace = brokenPlaces{}
	f.h = f.srv.ProductHandler()
	request := httptest.NewRequest(http.MethodGet, productPrefix+"/places", nil)
	if w := f.do(request); w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "/private") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
