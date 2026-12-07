package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
	wpstore "github.com/weaveplatform/spaceweave/internal/workplace/store"
)

// fakeAccess allows what holds lists ("plans.edit plan:x"), and remembers
// what it was told about owners.
type fakeAccess struct {
	holds    []string
	owned    []string
	disowned []string
	err      error
}

func (a *fakeAccess) Check(c idapi.Capability, object string, attrs idapi.Attrs) idapi.Decision {
	key := string(c) + " " + object
	return idapi.Decision{Allowed: slices.Contains(a.holds, key) ||
		c == idapi.PlansEdit && attrs["status"] == "draft" && slices.Contains(a.owned, object)}
}

func (a *fakeAccess) For(context.Context) (idapi.Checker, error) {
	if a.err != nil {
		return nil, a.err
	}
	return a, nil
}

func (a *fakeAccess) Own(_ context.Context, object string) error {
	a.owned = append(a.owned, object)
	return a.err
}

func (a *fakeAccess) Disown(_ context.Context, object string) error {
	a.disowned = append(a.disowned, object)
	return nil
}

func (a *fakeAccess) SyncParents(context.Context, []idapi.Tuple) error { return nil }

func (a *fakeAccess) MyAccess(context.Context) (map[string][]idapi.Capability, error) {
	if a.err != nil {
		return nil, a.err
	}
	return map[string][]idapi.Capability{"site:s": {idapi.PlansView}, "plan:stale": {idapi.PlansView}}, nil
}

func (a *fakeAccess) Owners(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, o := range a.owned {
		out[o] = "Priya"
	}
	return out, nil
}

// sha is a well-formed attachment id that names no attachment.
var sha = strings.Repeat("ab", 32)

func TestUnitPlansAreCheckedOneByOne(t *testing.T) {
	f := productFixture(t)
	seen, hidden := f.draftDrawing(), f.draftDrawing2()
	acc := &fakeAccess{holds: []string{"plans.view plan:" + seen.ID}}
	f.srv.Access = acc
	f.h = f.srv.ProductHandler()

	list := decode[struct{ Plans []struct{ ID string } }](t, f.get(productPrefix+"/floorplans"))
	if len(list.Plans) != 1 || list.Plans[0].ID != seen.ID {
		t.Fatalf("list %+v", list)
	}
	for path, want := range map[string]int{
		"/floorplans/" + seen.ID:                         http.StatusOK,
		"/floorplans/" + seen.ID + "/processing":         http.StatusOK,
		"/floorplans/" + hidden.ID:                       http.StatusNotFound,
		"/floorplans/" + hidden.ID + "/artifacts/source": http.StatusNotFound,
		"/floorplans/" + hidden.ID + "/files/" + sha:     http.StatusNotFound,
	} {
		if w := f.get(productPrefix + path); w.Code != want {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/floorplans/" + seen.ID + "/approve"},
		{http.MethodPost, "/floorplans/" + seen.ID + "/retrace"},
		{http.MethodDelete, "/floorplans/" + seen.ID},
		{http.MethodPut, "/floorplans/" + seen.ID + "/edit"},
		{http.MethodPost, "/floorplans/" + seen.ID + "/edit/publish"},
		{http.MethodDelete, "/floorplans/" + seen.ID + "/edit"},
		{http.MethodDelete, "/floorplans/" + seen.ID + "/files/" + sha},
	} {
		body := `{}`
		if c.method == http.MethodPut || c.path[len(c.path)-7:] == "publish" {
			body = `{"basedOn":"2026-01-01T00:00:00Z","furniture":[]}`
		}
		f.srv.Edits = catalog.Editor{Store: f.store, Validator: outlineValidator{}}
		f.h = f.srv.ProductHandler()
		if w := f.send(c.method, c.path, body); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	ct, body := productForm(t, "file", "space.png", pngBytes(t, 20, 20, 1), map[string]string{"role": "reference"})
	if w := f.post(productPrefix+"/floorplans/"+seen.ID+"/files", ct, body); w.Code != http.StatusForbidden {
		t.Errorf("attach: %d %s", w.Code, w.Body)
	}

	// The owner of a draft edits it; deleting forgets its relationships.
	acc.owned = []string{"plan:" + seen.ID}
	if w := f.send(http.MethodDelete, "/floorplans/"+seen.ID, ""); w.Code != http.StatusNoContent {
		t.Fatalf("owner deletes their draft: %d %s", w.Code, w.Body)
	}
	if !slices.Contains(acc.disowned, "plan:"+seen.ID) {
		t.Fatalf("disowned %v", acc.disowned)
	}

	// Whoever uploads owns the new plan.
	ct, body = productForm(t, "image", "new.png", pngBytes(t, 40, 40, 9), nil)
	w := f.post(productPrefix+"/floorplans", ct, body)
	if w.Code != http.StatusCreated || len(acc.owned) != 2 {
		t.Fatalf("upload %d %v", w.Code, acc.owned)
	}

	// No principal: refused as not signed in.
	acc.err = idapi.ErrUnauthenticated
	if w := f.get(productPrefix + "/floorplans"); w.Code != http.StatusUnauthorized {
		t.Fatalf("no principal: %d", w.Code)
	}
	if w := f.get(productPrefix + "/floorplans/" + hidden.ID); w.Code != http.StatusUnauthorized {
		t.Fatalf("no principal: %d", w.Code)
	}
	ct, body = productForm(t, "image", "other.png", pngBytes(t, 41, 41, 3), nil)
	if w := f.post(productPrefix+"/floorplans", ct, body); w.Code != http.StatusInternalServerError {
		t.Fatalf("owning fails: %d %s", w.Code, w.Body)
	}
}

func TestUnitLegacyRoutesCheckThePlan(t *testing.T) {
	f := newFixture(t)
	e := f.draftDrawing()
	acc := &fakeAccess{holds: []string{"plans.view plan:" + e.ID}}
	f.srv.Access = acc
	f.h = f.srv.Handler()
	if w := f.post("/api/plans/"+e.ID+"/approve", "application/json", nil); w.Code != http.StatusForbidden {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if w := f.del("/api/plans/" + e.ID + "/files/" + sha); w.Code != http.StatusForbidden {
		t.Fatalf("detach: %d %s", w.Code, w.Body)
	}
	ct, body := packageForm(t, "Floor 02 space.dwg", []byte(dwgBytes), "spaces", false)
	if w := f.post("/api/plans/"+e.ID+"/files", ct, body); w.Code != http.StatusForbidden {
		t.Fatalf("attach: %d %s", w.Code, w.Body)
	}
	acc.holds = nil
	if w := f.post("/api/plans/"+e.ID+"/approve", "application/json", nil); w.Code != http.StatusNotFound {
		t.Fatalf("hidden approve: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/plans/nonesuch/approve", "application/json", nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing plan: %d %s", w.Code, w.Body)
	}
	ct, body = form(t, "image", "legacy.png", pngBytes(t, 33, 33, 7))
	if w := f.post("/api/plans", ct, body); w.Code != http.StatusCreated || len(acc.owned) != 1 {
		t.Fatalf("legacy upload %d %v", w.Code, acc.owned)
	}
	acc.err = errors.New("identity down")
	ct, body = form(t, "image", "legacy2.png", pngBytes(t, 34, 34, 8))
	if w := f.post("/api/plans", ct, body); w.Code != http.StatusInternalServerError {
		t.Fatalf("legacy owning fails: %d", w.Code)
	}
}

func TestUnitMyAccess(t *testing.T) {
	f := productFixture(t)
	if w := f.get(productPrefix + "/me/access"); w.Code != http.StatusNotFound {
		t.Fatalf("without access: %d", w.Code)
	}
	e := f.draftDrawing()
	acc := &fakeAccess{holds: []string{"plans.view plan:" + e.ID}, owned: []string{"plan:" + e.ID}}
	f.srv.Access = acc
	f.h = f.srv.ProductHandler()
	w := f.get(productPrefix + "/me/access")
	matchesSchema(t, http.MethodGet, "/me/access", w)
	got := decode[struct {
		Objects map[string][]string
		Owners  map[string]string
	}](t, w)
	if !slices.Equal(got.Objects["plan:"+e.ID], []string{"plans.view", "plans.edit"}) || got.Objects["plan:stale"] != nil ||
		got.Objects["site:s"] == nil || got.Owners["plan:"+e.ID] != "Priya" {
		t.Fatalf("my access %+v", got)
	}
	acc.err = idapi.ErrUnauthenticated
	if w := f.get(productPrefix + "/me/access"); w.Code != http.StatusUnauthorized {
		t.Fatalf("no principal: %d", w.Code)
	}
}

func TestUnitPlacesShowOnlyWhatIsSeen(t *testing.T) {
	f := productFixture(t)
	ctx := context.Background()
	w, err := wpstore.New(t.TempDir(), wpapi.OrganisationInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	seen, other := f.draftDrawing(), f.draftDrawing2()
	for _, id := range []string{seen.ID, other.ID} {
		f.send(http.MethodPost, "/floorplans/"+id+"/approve", "{}")
	}
	for i, id := range []string{seen.ID, other.ID} {
		s, _ := w.CreateSite(ctx, wpapi.SiteInput{Name: []string{"London", "Leeds"}[i], Timezone: "UTC"})
		b, _ := w.CreateBuilding(ctx, s.ID, wpapi.BuildingInput{Name: "B"})
		fl, _ := w.CreateFloor(ctx, b.ID, wpapi.FloorInput{Name: "G"})
		if _, err := w.AssignPlan(ctx, fl.ID, 1, id, true); err != nil {
			t.Fatal(err)
		}
	}
	f.srv.Workplace = w
	f.srv.Access = &fakeAccess{holds: []string{"plans.view plan:" + seen.ID}}
	f.h = f.srv.ProductHandler()
	code, p := f.places()
	if code != http.StatusOK || len(p.Sites) != 1 || p.Sites[0].Name != "London" {
		t.Fatalf("%d %+v", code, p)
	}
	f.srv.Access = &fakeAccess{err: idapi.ErrUnauthenticated}
	f.h = f.srv.ProductHandler()
	if code, _ := f.places(); code != http.StatusUnauthorized {
		t.Fatalf("no principal: %d", code)
	}
}
