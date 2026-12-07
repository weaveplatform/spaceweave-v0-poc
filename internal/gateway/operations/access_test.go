package operations

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

// authorizer allows what may says, and records what it is told.
type authorizer struct {
	may       func(c idapi.Capability, object string) bool
	parents   [][]idapi.Tuple
	disowned  []string
	forErr    error
	syncErr   error
	disownErr error
}

func (a *authorizer) Check(c idapi.Capability, object string, _ idapi.Attrs) idapi.Decision {
	return idapi.Decision{Allowed: a.may(c, object)}
}

func (a *authorizer) For(context.Context) (idapi.Checker, error) {
	if a.forErr != nil {
		return nil, a.forErr
	}
	return a, nil
}
func (a *authorizer) Own(context.Context, string) error { return nil }
func (a *authorizer) Disown(_ context.Context, object string) error {
	a.disowned = append(a.disowned, object)
	return a.disownErr
}

func (a *authorizer) SyncParents(_ context.Context, p []idapi.Tuple) error {
	a.parents = append(a.parents, p)
	return a.syncErr
}

func (a *authorizer) MyAccess(context.Context) (map[string][]idapi.Capability, error) {
	return nil, nil //nolint:nilnil // not asked here
}
func (a *authorizer) Owners(context.Context) (map[string]string, error) { return nil, nil } //nolint:nilnil // not asked here

func TestUnitOperatorPlacesFollowTheGraph(t *testing.T) {
	p := newPlaceServer(t)
	all := &authorizer{may: func(idapi.Capability, string) bool { return true }}
	p.s.Authorizer = all
	london := p.create("/sites", `{"name":"London","timezone":"UTC"}`, "Site")
	leeds := p.create("/sites", `{"name":"Leeds","timezone":"UTC"}`, "Site")
	b1 := p.create("/sites/"+london+"/buildings", `{"name":"B1"}`, "Building")
	l3 := p.create("/buildings/"+b1+"/floors", `{"name":"L3","ordinal":3}`, "Floor")
	if code, _, text := p.do(http.MethodPut, "/floors/"+l3+"/plans/approved-plan?basedOn=1&current=true", "", "Floor"); code != 200 {
		t.Fatalf("%d %s", code, text)
	}
	last := all.parents[len(all.parents)-1]
	for _, want := range []string{
		"site:" + london + "#parent@organisation:default", "building:" + b1 + "#parent@site:" + london,
		"floor:" + l3 + "#parent@building:" + b1, "plan:approved-plan#parent@floor:" + l3,
	} {
		if !slices.ContainsFunc(last, func(t idapi.Tuple) bool { return t.Object+"#"+t.Relation+"@"+t.Subject == want }) {
			t.Fatalf("no %s in %+v", want, last)
		}
	}

	// Someone who manages London only: London's tree, and nothing else.
	p.s.Authorizer = &authorizer{may: func(c idapi.Capability, object string) bool {
		return c == idapi.PlacesManage && object != "organisation:default" && !strings.Contains(object, leeds)
	}}
	code, v, text := p.do(http.MethodGet, "/places", "", "Places")
	if sites := v["sites"].([]any); code != 200 || len(sites) != 1 || sites[0].(map[string]any)["name"] != "London" {
		t.Fatalf("%d %s", code, text)
	}
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/sites", `{"name":"York","timezone":"UTC"}`, 403},
		{http.MethodPut, "/organisation?basedOn=1", `{"name":"Acme"}`, 403},
		{http.MethodPut, "/sites/" + leeds + "?basedOn=1", `{"name":"Leeds","timezone":"UTC"}`, 403},
		{http.MethodDelete, "/sites/" + leeds + "?basedOn=1", ``, 403},
		{http.MethodPut, "/sites/" + london + "?basedOn=1", `{"name":"London","timezone":"Europe/London"}`, 200},
		{http.MethodDelete, "/floors/" + l3 + "/plans/approved-plan?basedOn=2", ``, 200},
	} {
		if code, _, text := p.do(c.method, c.path, c.body, ""); code != c.want {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, text)
		}
	}

	// Deleting a place forgets its relationships.
	p.s.Authorizer = all
	if code, _, text := p.do(http.MethodDelete, "/sites/"+leeds+"?basedOn=1", "", ""); code != 204 || !slices.Contains(all.disowned, "site:"+leeds) {
		t.Fatalf("%d %s %v", code, text, all.disowned)
	}
	for _, broken := range []*authorizer{
		{may: all.may, forErr: idapi.ErrUnauthenticated},
		{may: all.may, syncErr: errors.New("database down")},
		{may: all.may, disownErr: errors.New("database down")},
	} {
		p.s.Authorizer = broken
		code, _, _ := p.do(http.MethodPost, "/sites/"+london+"/buildings", `{"name":"X`+time.Now().Format("150405.000000")+`"}`, "")
		dcode, _, _ := p.do(http.MethodDelete, "/floors/"+l3+"?basedOn=3", "", "")
		gcode, _, _ := p.do(http.MethodGet, "/places", "", "")
		if code < 400 && dcode < 400 && gcode < 400 {
			t.Errorf("a broken authorizer let everything through: %d %d %d", code, dcode, gcode)
		}
	}
}

// accessAdmin answers every relationship question with fixed replies.
type accessAdmin struct{ err error }

func (a accessAdmin) Schema(context.Context) (idapi.Schema, error) {
	return idapi.Schema{Version: 1, Types: []idapi.TypeDef{}, Relations: []idapi.RelationDef{}, Cedar: "permit"}, a.err
}

func (a accessAdmin) Relationships(_ context.Context, q idapi.TupleQuery) ([]idapi.Tuple, error) {
	return []idapi.Tuple{{Object: q.Object, Relation: q.Relation, Subject: q.Subject, Origin: idapi.OriginDirect}}, a.err
}
func (a accessAdmin) Grant(_ context.Context, t idapi.Tuple) (idapi.Tuple, error) {
	t.Origin = idapi.OriginDirect
	return t, a.err
}
func (a accessAdmin) Revoke(context.Context, idapi.Tuple) error { return a.err }
func (a accessAdmin) Explain(context.Context, string, idapi.Capability, string) (idapi.Decision, error) {
	return idapi.Decision{Allowed: true, Path: []string{"x"}, Policy: "grant:plans.view"}, a.err
}

func (a accessAdmin) WhatCan(context.Context, string, idapi.Capability) ([]idapi.Reach, error) {
	return []idapi.Reach{{Object: "site:s", Path: []string{}}}, a.err
}

func (a accessAdmin) WhoCan(context.Context, string, idapi.Capability) ([]idapi.Reach, error) {
	return []idapi.Reach{{Subject: "user:u", Path: []string{}}}, a.err
}

func TestUnitOperatorAccessRoutes(t *testing.T) {
	p := newPlaceServer(t)
	routes := []struct{ method, path, body, schema string }{
		{http.MethodGet, "/access/schema", "", "AccessSchema"},
		{http.MethodGet, "/access/relationships?object=site:s&relation=viewer&subject=user:u", "", "RelationshipList"},
		{http.MethodPost, "/access/relationships", `{"object":"site:s","relation":"viewer","subject":"user:u"}`, "Relationship"},
		{http.MethodDelete, "/access/relationships?object=site:s&relation=viewer&subject=user:u", "", ""},
		{http.MethodPost, "/access/check", `{"subject":"user:u","capability":"plans.view","object":"site:s"}`, "AccessDecision"},
		{http.MethodGet, "/access/objects?subject=user:u&capability=plans.view", "", "ReachList"},
		{http.MethodGet, "/access/subjects?object=site:s&capability=plans.view", "", "ReachList"},
	}
	for _, r := range routes {
		if code, _, text := p.do(r.method, r.path, r.body, ""); code != 404 {
			t.Errorf("without access %s: %d %s", r.path, code, text)
		}
	}
	p.s.Access = accessAdmin{}
	for _, r := range routes {
		if code, _, text := p.do(r.method, r.path, r.body, r.schema); code >= 300 {
			t.Errorf("%s %s: %d %s", r.method, r.path, code, text)
		}
	}
	if code, _, _ := p.do(http.MethodPost, "/access/check", `{"subject":"user:u","nope":1}`, ""); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	p.s.Access = accessAdmin{err: idapi.ErrForbidden}
	for _, r := range routes {
		if code, _, text := p.do(r.method, r.path, r.body, ""); code != 403 {
			t.Errorf("refused %s: %d %s", r.path, code, text)
		}
	}
}
