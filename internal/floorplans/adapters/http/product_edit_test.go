package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

// outlineValidator refuses any item left of x = 0, as the plan checks
// refuse one outside the outline.
type outlineValidator struct{ err error }

func (v outlineValidator) Validate(_ context.Context, model []byte) ([]string, error) {
	var m struct{ Furniture []api.Item }
	if err := json.Unmarshal(model, &m); err != nil {
		return nil, err
	}
	var problems []string
	for _, it := range m.Furniture {
		if it["x"].(float64) < 0 {
			problems = append(problems, fmt.Sprintf("%s pokes outside the outline", it["id"]))
		}
	}
	return problems, v.err
}

// editFixture is a product server with one traced plan in review.
func editFixture(t *testing.T) (*fixture, api.Entry) {
	t.Helper()
	f := productFixture(t)
	f.srv.Edits = catalog.Editor{Store: f.store, Validator: outlineValidator{}}
	f.h = f.srv.ProductHandler()
	e := productUpload(t, f, "office.png", 1)
	for _, to := range []api.Status{api.Tracing, api.Draft} {
		if err := f.store.Transition(t.Context(), e.ID, to, nil); err != nil {
			t.Fatal(err)
		}
	}
	model := `{"title":"Office","furniture":[{"id":"f-1","type":"desk","x":1,"y":1,"w":1.6,"d":0.8,"rot":0}]}`
	if err := os.WriteFile(filepath.Join(f.store.PlanDir(e.ID), catalog.ModelFile), []byte(model), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _ = f.store.Get(e.ID)
	return f, e
}

func editBody(basedOn time.Time, xs ...float64) string {
	items := make([]string, len(xs))
	for i, x := range xs {
		items[i] = fmt.Sprintf(`{"id":"f-%d","type":"desk","x":%g,"y":1,"w":1.6,"d":0.8,"rot":0}`, i+1, x)
	}
	return fmt.Sprintf(`{"basedOn":%q,"furniture":[%s]}`, basedOn.Format(time.RFC3339Nano), strings.Join(items, ","))
}

func (f *fixture) send(method, path, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, productPrefix+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(RequestHeader, "1")
	return f.do(r)
}

// matchesSchema checks a reply against the published contract.
func matchesSchema(t *testing.T, method, route string, w *httptest.ResponseRecorder) {
	t.Helper()
	spec, err := transport.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	item := spec.Paths.Value(route)
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: httptest.NewRequest(method, productPrefix+route, nil),
			Route: &routers.Route{
				Spec: spec, Path: route, PathItem: item, Method: method, Operation: item.GetOperation(method),
			},
		},
		Status: w.Code, Header: w.Header(),
	}
	if err := openapi3filter.ValidateResponse(t.Context(), input.SetBodyBytes(w.Body.Bytes())); err != nil {
		t.Fatalf("%s %s violates the published schema: %s: %v", method, route, w.Body.String(), err)
	}
}

func TestUnitProductLayoutEdits(t *testing.T) {
	f, e := editFixture(t)
	edit := "/floorplans/" + e.ID + "/edit"

	w := f.send(http.MethodPut, edit, editBody(e.UpdatedAt, 2, 3))
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	matchesSchema(t, http.MethodPut, "/floorplans/{id}/edit", w)
	var saved api.Entry
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || saved.EditDraft == nil || saved.Status != api.Draft {
		t.Fatalf("%+v %v", saved, err)
	}
	if r := f.do(httptest.NewRequest(http.MethodGet, productPrefix+"/floorplans/"+e.ID+"/artifacts/edit", nil)); r.Code != http.StatusOK ||
		!strings.Contains(r.Body.String(), `"basedOn"`) {
		t.Fatalf("edit artifact: %d %s", r.Code, r.Body.String())
	}

	w = f.send(http.MethodDelete, edit, "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "editDraft") {
		t.Fatalf("discard: %d %s", w.Code, w.Body.String())
	}
	matchesSchema(t, http.MethodDelete, "/floorplans/{id}/edit", w)

	w = f.send(http.MethodPost, edit+"/publish", editBody(e.UpdatedAt, 4))
	if w.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", w.Code, w.Body.String())
	}
	matchesSchema(t, http.MethodPost, "/floorplans/{id}/edit/publish", w)
	var reply reviewReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || reply.Was != api.Draft ||
		reply.Plan.Status != api.Approved || reply.Plan.EditedAt == nil {
		t.Fatalf("%+v %v", reply, err)
	}
	if r := f.do(httptest.NewRequest(http.MethodGet, productPrefix+"/floorplans/"+e.ID+"/artifacts/traced", nil)); r.Code != http.StatusOK ||
		!strings.Contains(r.Body.String(), `"x":1`) {
		t.Fatalf("traced artifact: %d %s", r.Code, r.Body.String())
	}

	// The editor loaded the plan before the publish: its edit is stale.
	w = f.send(http.MethodPut, edit, editBody(e.UpdatedAt, 5))
	assertProblem(t, w, http.StatusConflict)
	matchesSchema(t, http.MethodPut, "/floorplans/{id}/edit", w)
}

func TestUnitProductLayoutEditsAreRefused(t *testing.T) {
	f, e := editFixture(t)
	edit := "/floorplans/" + e.ID + "/edit"

	w := f.send(http.MethodPut, edit, editBody(e.UpdatedAt, -1))
	assertProblem(t, w, http.StatusUnprocessableEntity)
	if !strings.Contains(w.Body.String(), "f-1 pokes outside the outline") {
		t.Fatalf("the reviewer is told what to fix: %s", w.Body.String())
	}
	xs := make([]float64, maxEditProblems+5)
	for i := range xs {
		xs[i] = -1
	}
	w = f.send(http.MethodPost, edit+"/publish", editBody(e.UpdatedAt, xs...))
	assertProblem(t, w, http.StatusUnprocessableEntity)
	if !strings.Contains(w.Body.String(), `outline; …"`) ||
		strings.Contains(w.Body.String(), fmt.Sprintf("f-%d ", maxEditProblems+1)) {
		t.Fatalf("problems are capped: %s", w.Body.String())
	}

	at := e.UpdatedAt.Format(time.RFC3339Nano)
	// An unknown item field, a field in capitals, no basedOn, a null, and
	// no body at all.
	for _, body := range []string{
		`{"basedOn":"` + at + `","furniture":[{"id":"a","type":"desk","x":1,"y":1,"colour":"red"}]}`,
		`{"basedOn":"` + at + `","FURNITURE":[]}`,
		`{"furniture":[]}`,
		`{"basedOn":"` + at + `","furniture":[{"id":"a","type":"desk","x":null,"y":1}]}`,
		``,
	} {
		w := f.send(http.MethodPut, edit, body)
		if w.Code != http.StatusBadRequest && w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}

	assertProblem(t, f.send(http.MethodPut, "/floorplans/missing/edit", editBody(e.UpdatedAt, 1)), http.StatusNotFound)
	assertProblem(t, f.send(http.MethodDelete, "/floorplans/missing/edit", ""), http.StatusNotFound)

	huge := `{"basedOn":"` + at + `","furniture":[` + strings.Repeat(`{"id":"a","type":"desk","x":1,"y":1},`, maxEditBody/36) + `]}`
	assertProblem(t, f.send(http.MethodPut, edit, huge), http.StatusRequestEntityTooLarge)

	// A validator that cannot run is the server's failure, not the edit's.
	f.srv.Edits = catalog.Editor{Store: f.store, Validator: outlineValidator{err: errors.New("node crashed")}}
	f.h = f.srv.ProductHandler()
	assertProblem(t, f.send(http.MethodPut, edit, editBody(e.UpdatedAt, 1)), http.StatusInternalServerError)

	// Without an editor the routes are not there.
	f.srv.Edits = nil
	f.h = f.srv.ProductHandler()
	for _, r := range []struct{ method, path string }{
		{http.MethodPut, edit}, {http.MethodPost, edit + "/publish"}, {http.MethodDelete, edit},
	} {
		assertProblem(t, f.send(r.method, r.path, editBody(e.UpdatedAt, 1)), http.StatusNotFound)
	}
}
