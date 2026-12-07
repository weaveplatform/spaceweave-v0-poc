package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
)

func TestUnitProductDeleteFloorplan(t *testing.T) {
	f := productFixture(t)
	e := productUpload(t, f, "office.png", 1)
	for _, to := range []api.Status{api.Tracing, api.Draft, api.Approved} {
		if err := f.store.Transition(t.Context(), e.ID, to, nil); err != nil {
			t.Fatal(err)
		}
	}
	path := "/floorplans/" + e.ID

	w := f.send(http.MethodDelete, path, "")
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("delete: %d %q", w.Code, w.Body.String())
	}
	matchesSchema(t, http.MethodDelete, "/floorplans/{id}", w)
	assertProblem(t, f.send(http.MethodGet, path, ""), http.StatusNotFound)
	w = f.send(http.MethodDelete, path, "")
	assertProblem(t, w, http.StatusNotFound)
	matchesSchema(t, http.MethodDelete, "/floorplans/{id}", w)

	// A plan being traced cannot be deleted under the worker.
	busy := productUpload(t, f, "busy.png", 2)
	if err := f.store.Transition(t.Context(), busy.ID, api.Tracing, nil); err != nil {
		t.Fatal(err)
	}
	assertProblem(t, f.send(http.MethodDelete, "/floorplans/"+busy.ID, ""), http.StatusConflict)

	// Deleting is a guarded write: without the header nothing is deleted.
	unguarded := f.do(httptest.NewRequest(http.MethodDelete, productPrefix+"/floorplans/"+busy.ID, nil))
	assertProblem(t, unguarded, http.StatusBadRequest)
	if _, err := f.store.Get(busy.ID); err != nil {
		t.Fatal("an unguarded delete removed the plan")
	}
}
