package core

import (
	"slices"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

func TestUnitAccessParsing(t *testing.T) {
	for _, c := range []struct {
		in       string
		typ, id  string
		rel      string
		obj, sub bool
	}{
		{"site:s1", "site", "s1", "", true, true},
		{"group:g#member", "group", "g", "member", false, true},
		{"group:g#", "group", "", "", false, false},
		{"site", "", "", "", false, false},
		{":x", "", "x", "", false, false},
	} {
		if _, _, ok := Object(c.in); ok != c.obj {
			t.Errorf("Object(%q) ok %v", c.in, ok)
		}
		typ, _, rel, ok := Subject(c.in)
		if ok != c.sub || (ok && (typ != c.typ || rel != c.rel)) {
			t.Errorf("Subject(%q) = %q %q %v", c.in, typ, rel, ok)
		}
	}
	if Permissions("nonsense") != nil || len(Permissions(api.TypeOrganisation)) != len(api.Capabilities) {
		t.Fatal("permissions")
	}
	for name, want := range map[string]string{"London Facilities": "london-facilities", "ops@acme.com": "ops-acme-com", "--": ""} {
		if got, ok := GroupID(name); got != want || ok != (want != "") {
			t.Errorf("GroupID(%q) = %q %v", name, got, ok)
		}
	}
	if got, ok := GroupID("a-very-long-group-name-that-goes-on-and-on-and-on"); !ok || len(got) > 40 {
		t.Errorf("long group %q %v", got, ok)
	}
}

func TestUnitAccessCheckTuple(t *testing.T) {
	rels := Relations(BuiltInRoles())
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for _, c := range []struct {
		t  api.Tuple
		ok bool
	}{
		{api.Tuple{Object: "site:s", Relation: api.RoleEditor, Subject: "user:u"}, true},
		{api.Tuple{Object: "site:s", Relation: api.RoleEditor, Subject: "group:g#member", ValidUntil: &future}, true},
		{api.Tuple{Object: "group:g", Relation: api.RelMember, Subject: "user:u"}, true},
		{api.Tuple{Object: "nowhere", Relation: api.RoleEditor, Subject: "user:u"}, false},
		{api.Tuple{Object: "thing:x", Relation: api.RoleEditor, Subject: "user:u"}, false},
		{api.Tuple{Object: "group:Bad_Id", Relation: api.RelMember, Subject: "user:u"}, false},
		{api.Tuple{Object: "site:s", Relation: api.RoleEditor, Subject: "nobody"}, false},
		{api.Tuple{Object: "site:s", Relation: api.RelParent, Subject: "organisation:default"}, false},
		{api.Tuple{Object: "site:s", Relation: "nonsense", Subject: "user:u"}, false},
		{api.Tuple{Object: "site:s", Relation: api.RelMember, Subject: "user:u"}, false},
		{api.Tuple{Object: "site:s", Relation: api.RoleEditor, Subject: "site:x"}, false},
		{api.Tuple{Object: "group:g", Relation: api.RelMember, Subject: "group:g#member"}, false},
		{api.Tuple{Object: "site:s", Relation: api.RoleEditor, Subject: "user:u", ValidUntil: &past}, false},
		{api.Tuple{Object: "site:s", Relation: string(api.PlansView), Subject: "user:u"}, false},
		{api.Tuple{Object: "organisation:default", Relation: string(api.PlansView), Subject: "application:a"}, true},
	} {
		if got := CheckTuple(c.t, rels, now); (len(got) == 0) != c.ok {
			t.Errorf("%s: %v", String(c.t), got)
		}
	}
}

func TestUnitAccessGraph(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	gone := now.Add(-time.Minute)
	g := Build(Relations(BuiltInRoles()), []api.Tuple{
		{Object: "site:s", Relation: api.RelParent, Subject: api.OrganisationObject},
		{Object: "floor:f", Relation: api.RelParent, Subject: "site:s"},
		{Object: "plan:p", Relation: api.RelParent, Subject: "floor:f"},
		{Object: "site:s", Relation: api.RoleViewer, Subject: "user:u"},
		{Object: "site:s", Relation: api.RoleEditor, Subject: "user:old", ValidUntil: &gone},
		{Object: "plan:loose", Relation: api.RelOwner, Subject: "user:o"},
		{Object: "bad", Relation: api.RoleViewer, Subject: "user:u"},
	}, now)
	if d := g.Explain("user:u", api.PlansView, "plan:p", nil); !d.Allowed || len(d.Path) != 4 {
		t.Fatalf("inherited view %+v", d)
	}
	if d := g.Explain("user:old", api.PlansView, "plan:p", nil); d.Allowed {
		t.Fatal("expired editor still reaches")
	}
	if d := g.Explain("user:o", api.PlansEdit, "plan:loose", api.Attrs{"status": "draft"}); !d.Allowed {
		t.Fatal("owner can't edit their draft")
	}
	if d := g.Explain("user:o", api.PlansEdit, "plan:loose", api.Attrs{"status": "approved"}); d.Allowed {
		t.Fatal("owner edits an approved plan")
	}
	if g.Target(api.PlansView, "plan:unknown") != api.OrganisationObject+"#plans.view" || g.Target(api.PlansView, "site:s") != "site:s#plans.view" {
		t.Fatal("targets")
	}
	if !g.Reaches("user:u", "site:s#viewer") || g.Reaches("user:u", "site:s#editor") {
		t.Fatal("reaches")
	}
	if !slices.Contains(g.Objects(), "plan:loose") || slices.Contains(g.Objects(), "bad") {
		t.Fatalf("objects %v", g.Objects())
	}
	if what := g.WhatCan("user:u", api.PlansView); len(what) != 3 {
		t.Fatalf("what can %+v", what)
	}
	who := g.WhoCan("plan:p", api.PlansView)
	if len(who) != 1 || who[0].Subject != "user:u" {
		t.Fatalf("who can %+v", who)
	}
}
