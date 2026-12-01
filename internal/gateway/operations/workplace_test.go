package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/weaveplatform/spaceweave/api"
	plans "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	wp "github.com/weaveplatform/spaceweave/internal/workplace/api"
	"github.com/weaveplatform/spaceweave/internal/workplace/store"
)

type planList []plans.Entry

func (p planList) List() ([]plans.Entry, error) {
	if p == nil {
		return nil, errors.New("catalogue unreadable")
	}
	return p, nil
}

type placeServer struct {
	t   *testing.T
	s   *Server
	doc *openapi3.T
}

func newPlaceServer(t *testing.T) *placeServer {
	t.Helper()
	w, err := store.New(t.TempDir(), wp.OrganisationInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := openapi3.NewLoader().LoadFromData(api.Operator)
	if err != nil {
		t.Fatal(err)
	}
	return &placeServer{t: t, doc: doc, s: &Server{
		Token: "operator-secret", Workplace: w,
		Plans: planList{{ID: "draft-plan", Status: plans.Draft}, {ID: "approved-plan", Status: plans.Approved}},
	}}
}

// do sends a request; a 2xx reply is checked against schema (when one is
// named) and decoded.
func (p *placeServer) do(method, path, body, schema string) (int, map[string]any, string) {
	p.t.Helper()
	req := httptest.NewRequest(method, "/operator/v1"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer operator-secret")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	p.s.Handler().ServeHTTP(w, req)
	if w.Code >= 300 || schema == "" {
		return w.Code, nil, w.Body.String()
	}
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		p.t.Fatal(err)
	}
	if err := p.doc.Components.Schemas[schema].Value.VisitJSON(v); err != nil {
		p.t.Fatalf("reply violates %s: %v\n%s", schema, err, w.Body.String())
	}
	return w.Code, v, w.Body.String()
}

func (p *placeServer) create(path, body string, schema string) string {
	p.t.Helper()
	code, v, text := p.do(http.MethodPost, path, body, schema)
	if code != http.StatusCreated {
		p.t.Fatalf("%s: %d %s", path, code, text)
	}
	return v["id"].(string)
}

func TestUnitOperatorPlaces(t *testing.T) {
	p := newPlaceServer(t)
	site := p.create("/sites", `{"name":"HQ","timezone":"Europe/London","latitude":51.5,"longitude":-0.12}`, "Site")
	building := p.create("/sites/"+site+"/buildings", `{"name":"Tower A"}`, "Building")
	floor := p.create("/buildings/"+building+"/floors", `{"name":"Level 1","ordinal":1}`, "Floor")

	code, v, text := p.do(http.MethodPut, "/organisation?basedOn=1", `{"name":"Acme Ltd","region":"eu-west"}`, "Organisation")
	if code != 200 || v["name"] != "Acme Ltd" || v["version"] != 2.0 {
		t.Fatalf("%d %s", code, text)
	}
	for _, c := range []struct{ path, body, schema string }{
		{"/sites/" + site + "?basedOn=1", `{"name":"Head office","timezone":"UTC"}`, "Site"},
		{"/buildings/" + building + "?basedOn=1", `{"name":"Tower B"}`, "Building"},
		{"/floors/" + floor + "?basedOn=1", `{"name":"Level 2","ordinal":2}`, "Floor"},
	} {
		if code, _, text := p.do(http.MethodPut, c.path, c.body, c.schema); code != 200 {
			t.Fatalf("%s: %d %s", c.path, code, text)
		}
	}

	// A draft can be a revision but not current; an approved plan can be both.
	if code, v, text := p.do(http.MethodPut, "/floors/"+floor+"/plans/draft-plan?basedOn=2", "", "Floor"); code != 200 || v["current"] != nil {
		t.Fatalf("%d %s", code, text)
	}
	if code, _, text := p.do(http.MethodPut, "/floors/"+floor+"/plans/draft-plan?basedOn=3&current=true", "", ""); code != 409 ||
		!strings.Contains(text, "Only an approved floor plan can be current; this one is draft.") {
		t.Fatalf("%d %s", code, text)
	}
	if code, v, text := p.do(http.MethodPut, "/floors/"+floor+"/plans/approved-plan?basedOn=3&current=true", "", "Floor"); code != 200 ||
		v["current"] != "approved-plan" || len(v["plans"].([]any)) != 2 {
		t.Fatalf("%d %s", code, text)
	}

	code, v, text = p.do(http.MethodGet, "/places", "", "Places")
	sites := v["sites"].([]any)
	if code != 200 || len(sites) != 1 {
		t.Fatalf("%d %s", code, text)
	}
	floors := sites[0].(map[string]any)["buildings"].([]any)[0].(map[string]any)["floors"].([]any)
	if f := floors[0].(map[string]any); f["name"] != "Level 2" || len(f["plans"].([]any)) != 2 {
		t.Fatalf("operators see every plan: %s", text)
	}

	// Deletes go bottom up; a parent with children is refused.
	if code, _, text := p.do(http.MethodDelete, "/buildings/"+building+"?basedOn=2", "", ""); code != 409 ||
		!strings.Contains(text, "Tower B has 1 floor; delete them first.") {
		t.Fatalf("%d %s", code, text)
	}
	for _, step := range []struct {
		method, path string
		want         int
	}{
		{http.MethodDelete, "/floors/" + floor + "/plans/approved-plan?basedOn=4", 200},
		{http.MethodDelete, "/floors/" + floor + "/plans/draft-plan?basedOn=5", 200},
		{http.MethodDelete, "/floors/" + floor + "?basedOn=6", 204},
		{http.MethodDelete, "/buildings/" + building + "?basedOn=2", 204},
		{http.MethodDelete, "/sites/" + site + "?basedOn=2", 204},
	} {
		schema := ""
		if step.want == 200 {
			schema = "Floor"
		}
		if code, _, text := p.do(step.method, step.path, "", schema); code != step.want {
			t.Fatalf("%s: %d %s", step.path, code, text)
		}
	}
}

func TestUnitOperatorPlaceRefusals(t *testing.T) {
	p := newPlaceServer(t)
	site := p.create("/sites", `{"name":"HQ","timezone":"UTC"}`, "Site")
	floorless := p.create("/sites/"+site+"/buildings", `{"name":"A"}`, "Building")
	floor := p.create("/buildings/"+floorless+"/floors", `{"name":"L1","ordinal":1}`, "Floor")
	other := p.create("/buildings/"+floorless+"/floors", `{"name":"L2","ordinal":2}`, "Floor")
	if code, _, text := p.do(http.MethodPut, "/floors/"+floor+"/plans/draft-plan?basedOn=1", "", "Floor"); code != 200 {
		t.Fatalf("%d %s", code, text)
	}
	for name, c := range map[string]struct {
		method, path, body string
		status             int
		detail             string
	}{
		"unknown field":   {http.MethodPost, "/sites", `{"name":"North","timezone":"UTC","tz":"x"}`, 400, `unknown field \"tz\"`},
		"trailing data":   {http.MethodPost, "/sites", `{"name":"North","timezone":"UTC"} {}`, 400, "unexpected data"},
		"no body":         {http.MethodPost, "/sites", ``, 400, ""},
		"invalid":         {http.MethodPost, "/sites", `{"name":"North","timezone":"Mars/Olympus"}`, 422, "not a known IANA timezone"},
		"twin":            {http.MethodPost, "/sites", `{"name":"hq","timezone":"UTC"}`, 422, "already a site called hq"},
		"stale":           {http.MethodPut, "/sites/" + site + "?basedOn=9", `{"name":"HQ","timezone":"UTC"}`, 409, "Reload it"},
		"missing":         {http.MethodPut, "/sites/nope?basedOn=1", `{"name":"HQ","timezone":"UTC"}`, 404, "no such place"},
		"no basedOn":      {http.MethodPut, "/sites/" + site, `{"name":"HQ","timezone":"UTC"}`, 400, ""},
		"no parent":       {http.MethodPost, "/sites/nope/buildings", `{"name":"B"}`, 404, ""},
		"unknown plan":    {http.MethodPut, "/floors/" + other + "/plans/nope?basedOn=1", "", 404, "no such floor plan"},
		"on another":      {http.MethodPut, "/floors/" + other + "/plans/draft-plan?basedOn=1", "", 409, "The plan is on L1; unassign it there first."},
		"floor with plan": {http.MethodDelete, "/floors/" + floor + "?basedOn=2", "", 409, "L1 has 1 floor plan"},
		"not assigned":    {http.MethodDelete, "/floors/" + other + "/plans/approved-plan?basedOn=1", "", 404, ""},
		"unassign gone":   {http.MethodDelete, "/floors/nope/plans/approved-plan?basedOn=1", "", 404, ""},
		"delete gone":     {http.MethodDelete, "/sites/nope?basedOn=1", "", 404, ""},
	} {
		code, _, text := p.do(c.method, c.path, c.body, "")
		if code != c.status || !strings.Contains(text, c.detail) {
			t.Errorf("%s: %d %s", name, code, text)
		}
	}
	// Product credentials are not operator credentials.
	req := httptest.NewRequest(http.MethodPost, "/operator/v1/sites", strings.NewReader(`{"name":"X","timezone":"UTC"}`))
	req.Header.Set("Authorization", "Bearer product-secret")
	w := httptest.NewRecorder()
	p.s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%d", w.Code)
	}
}

func TestUnitOperatorPlacesUnavailable(t *testing.T) {
	p := newPlaceServer(t)
	floorID := func() string {
		site := p.create("/sites", `{"name":"HQ","timezone":"UTC"}`, "Site")
		b := p.create("/sites/"+site+"/buildings", `{"name":"A"}`, "Building")
		return p.create("/buildings/"+b+"/floors", `{"name":"L1","ordinal":1}`, "Floor")
	}()
	p.s.Plans = planList(nil)
	if code, _, text := p.do(http.MethodPut, "/floors/"+floorID+"/plans/x?basedOn=1", "", ""); code != 503 {
		t.Fatalf("%d %s", code, text)
	}
	p.s.Plans = nil
	if code, _, _ := p.do(http.MethodPut, "/floors/"+floorID+"/plans/x?basedOn=1", "", ""); code != 503 {
		t.Fatal(code)
	}

	p.s.Workplace = broken{}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/places", ""},
		{http.MethodPost, "/sites", `{"name":"HQ","timezone":"UTC"}`},
		{http.MethodDelete, "/sites/x?basedOn=1", ""},
		{http.MethodDelete, "/floors/x/plans/y?basedOn=1", ""},
	} {
		if code, _, text := p.do(c.method, c.path, c.body, ""); code != 503 {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, text)
		}
	}

	p.s.Workplace = nil
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/places", ""},
		{http.MethodPost, "/sites", `{"name":"HQ","timezone":"UTC"}`},
		{http.MethodDelete, "/sites/x?basedOn=1", ""},
		{http.MethodPut, "/floors/x/plans/y?basedOn=1", ""},
		{http.MethodDelete, "/floors/x/plans/y?basedOn=1", ""},
	} {
		if code, _, text := p.do(c.method, c.path, c.body, ""); code != 404 || !strings.Contains(text, "not served here") {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, text)
		}
	}
}

// broken is a workplace whose storage has failed.
type broken struct{ Workplace }

var errBroken = errors.New("disk on fire")

func (broken) Places(context.Context) (wp.Places, error) { return wp.Places{}, errBroken }
func (broken) CreateSite(context.Context, wp.SiteInput) (wp.Site, error) {
	return wp.Site{}, errBroken
}
func (broken) DeleteSite(context.Context, string, int) error { return errBroken }
func (broken) UnassignPlan(context.Context, string, int, string) (wp.Floor, error) {
	return wp.Floor{}, errBroken
}

func TestUnitPlaceFailureLimitsProblems(t *testing.T) {
	problems := make([]string, maxProblems+3)
	for i := range problems {
		problems[i] = fmt.Sprint("p", i)
	}
	err := placeFailure(&wp.InvalidError{Problems: problems})
	if !strings.HasSuffix(err.Error(), "; and 3 more") {
		t.Fatal(err)
	}
	if upper("") != "" {
		t.Fatal("upper")
	}
}
