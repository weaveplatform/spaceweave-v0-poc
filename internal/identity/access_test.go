package identity_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// places is a small estate: two sites, a building in each, a floor in each
// building and a plan on each floor, and one plan on no floor.
var places = []api.Tuple{
	{Object: "site:s1", Relation: api.RelParent, Subject: api.OrganisationObject},
	{Object: "site:s2", Relation: api.RelParent, Subject: api.OrganisationObject},
	{Object: "building:b1", Relation: api.RelParent, Subject: "site:s1"},
	{Object: "building:b2", Relation: api.RelParent, Subject: "site:s2"},
	{Object: "floor:f1", Relation: api.RelParent, Subject: "building:b1"},
	{Object: "floor:f2", Relation: api.RelParent, Subject: "building:b2"},
	{Object: "plan:p1", Relation: api.RelParent, Subject: "floor:f1"},
	{Object: "plan:p2", Relation: api.RelParent, Subject: "floor:f2"},
}

// estate sets the places up and invites raj, who holds nothing yet.
func (k *kit) estate(t *testing.T) (admin, raj context.Context, rajID string) {
	t.Helper()
	admin = k.setUp(t)
	if err := k.m.SyncParents(admin, places); err != nil {
		t.Fatal(err)
	}
	raj, s := k.invite(t, admin, "raj@example.com")
	return admin, raj, s.Principal.ID
}

func (k *kit) grant(t *testing.T, admin context.Context, object, relation, subject string) {
	t.Helper()
	if _, err := k.m.Grant(admin, api.Tuple{Object: object, Relation: relation, Subject: subject}); err != nil {
		t.Fatalf("grant %s#%s@%s: %v", object, relation, subject, err)
	}
}

func (k *kit) allowed(t *testing.T, who context.Context, c api.Capability, object, status string) bool {
	t.Helper()
	ch, err := k.m.For(who)
	if err != nil {
		t.Fatal(err)
	}
	return ch.Check(c, object, api.Attrs{"status": status}).Allowed
}

func testAccessInheritance(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	if k.allowed(t, raj, api.PlansView, "plan:p1", "approved") {
		t.Fatal("raj sees a plan before holding anything")
	}
	k.grant(t, admin, "floor:f1", api.RoleEditor, "user:"+rajID)
	for _, c := range []api.Capability{api.PlansView, api.PlansEdit, api.PlansReview} {
		if !k.allowed(t, raj, c, "plan:p1", "approved") {
			t.Fatalf("editor on f1 can't %s plan p1", c)
		}
	}
	for _, refused := range []struct {
		c      api.Capability
		object string
	}{{api.PlansView, "plan:p2"}, {api.PlansView, "plan:p9"}, {api.PlacesManage, "floor:f1"}, {api.PlansEdit, "site:s1"}} {
		if k.allowed(t, raj, refused.c, refused.object, "") {
			t.Fatalf("editor on f1 may %s %s", refused.c, refused.object)
		}
	}
	d, err := k.m.Explain(admin, "user:"+rajID, api.PlansEdit, "plan:p1")
	if err != nil || !d.Allowed || d.Policy != "grant:plans.edit" || len(d.Path) != 3 {
		t.Fatalf("explain %+v %v", d, err)
	}
	// Held on f1 only: the route gate lets raj through, nothing org-wide.
	me, _, err := k.m.Me(raj)
	if err != nil || len(me.Capabilities) != 0 {
		t.Fatalf("org capabilities %+v %v", me.Capabilities, err)
	}
	s, err := k.m.Session(t.Context(), sessionOf(t, k, "raj@example.com"))
	if err != nil || !s.HoldsSomewhere(api.PlansEdit) || s.Has(api.PlansEdit) {
		t.Fatalf("somewhere %+v %v", s, err)
	}
	mine, err := k.m.MyAccess(raj)
	if err != nil || !slices.Contains(mine["plan:p1"], api.PlansEdit) || mine["plan:p2"] != nil {
		t.Fatalf("my access %v %v", mine, err)
	}
	// An organisation administrator reaches everything, including a plan
	// on no floor and one no relationship names yet.
	for _, object := range []string{"plan:p1", "plan:p2", "plan:new", "site:s2"} {
		if !k.allowed(t, admin, api.PlansView, object, "") {
			t.Fatalf("administrator can't see %s", object)
		}
	}
}

func sessionOf(t *testing.T, k *kit, email string) string {
	t.Helper()
	s, err := k.m.SignIn(t.Context(), api.Credentials{Email: email, Password: "a long enough password"})
	if err != nil {
		t.Fatal(err)
	}
	return s.Secret
}

func testAccessUsersets(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	k.grant(t, admin, "group:facilities", api.RelMember, "user:"+rajID)
	k.grant(t, admin, "site:s2", api.RoleAdministrator, "group:facilities#member")
	if !k.allowed(t, raj, api.PlacesManage, "floor:f2", "") || !k.allowed(t, raj, api.PlansReview, "plan:p2", "draft") {
		t.Fatal("a group member doesn't hold what the group holds")
	}
	if k.allowed(t, raj, api.IdentityManage, "site:s2", "") {
		t.Fatal("identity.manage is held on the organisation only")
	}
	who, err := k.m.WhoCan(admin, "plan:p2", api.PlansEdit)
	if err != nil || !slices.ContainsFunc(who, func(r api.Reach) bool { return r.Subject == "group:facilities#member" }) ||
		!slices.ContainsFunc(who, func(r api.Reach) bool { return r.Subject == "user:"+rajID }) {
		t.Fatalf("who can %+v %v", who, err)
	}
	if err := k.m.Revoke(admin, api.Tuple{Object: "group:facilities", Relation: api.RelMember, Subject: "user:" + rajID}); err != nil {
		t.Fatal(err)
	}
	if k.allowed(t, raj, api.PlansView, "plan:p2", "") {
		t.Fatal("leaving the group kept its access")
	}
	if _, err := k.m.Grant(admin, api.Tuple{Object: "group:facilities", Relation: api.RelMember, Subject: "group:facilities#member"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("group in itself: %v", err)
	}
}

func testAccessExpiry(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	soon := k.clock().Add(time.Hour)
	if _, err := k.m.Grant(admin, api.Tuple{Object: "site:s1", Relation: api.RoleReviewer, Subject: "user:" + rajID, ValidUntil: &soon}); err != nil {
		t.Fatal(err)
	}
	if !k.allowed(t, raj, api.PlansReview, "plan:p1", "draft") {
		t.Fatal("an unexpired reviewer can't review")
	}
	k.advance(2 * time.Hour)
	if k.allowed(t, raj, api.PlansReview, "plan:p1", "draft") || k.allowed(t, raj, api.PlansView, "plan:p1", "") {
		t.Fatal("an expired relationship still grants")
	}
	past := k.clock().Add(-time.Minute)
	if _, err := k.m.Grant(admin, api.Tuple{Object: "site:s1", Relation: api.RoleViewer, Subject: "user:" + rajID, ValidUntil: &past}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("grant ending in the past: %v", err)
	}
}

func testAccessOwnership(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	if err := k.m.Own(raj, "plan:upload"); err != nil {
		t.Fatal(err)
	}
	if err := k.m.Own(raj, "plan:upload"); err != nil {
		t.Fatalf("owning twice: %v", err)
	}
	if !k.allowed(t, raj, api.PlansView, "plan:upload", "queued") || !k.allowed(t, raj, api.PlansEdit, "plan:upload", "draft") {
		t.Fatal("an owner can't see or edit their draft")
	}
	if k.allowed(t, raj, api.PlansEdit, "plan:upload", "approved") || k.allowed(t, raj, api.PlansReview, "plan:upload", "draft") {
		t.Fatal("an owner edits an approved plan, or reviews their own")
	}
	ch, _ := k.m.For(raj)
	if d := ch.Check(api.PlansEdit, "plan:upload", api.Attrs{"status": "draft"}); d.Policy != "owner-edits-own-draft" || !strings.Contains(strings.Join(d.Path, " "), "owners edit") {
		t.Fatalf("owner decision %+v", d)
	}
	owners, err := k.m.Owners(admin)
	if err != nil || owners["plan:upload"] != "Person raj@example.com" {
		t.Fatalf("owners %v %v", owners, err)
	}
	if err := k.m.Disown(admin, "plan:upload"); err != nil {
		t.Fatal(err)
	}
	if k.allowed(t, raj, api.PlansView, "plan:upload", "draft") {
		t.Fatal("a deleted plan's owner still sees it")
	}
	// Applications own nothing; someone not signed in can't own.
	app := api.WithPrincipal(t.Context(), api.Principal{ID: "tok_x", Kind: api.KindApplication})
	if err := k.m.Own(app, "plan:x"); err != nil {
		t.Fatal(err)
	}
	if err := k.m.Own(t.Context(), "plan:x"); err != nil {
		t.Fatal(err)
	}
	if owners, _ := k.m.Owners(admin); owners["plan:x"] != "" {
		t.Fatalf("an application owns a plan: %v", owners)
	}
	_ = rajID
}

func testAccessEscalation(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	adminID, _ := api.PrincipalFrom(admin)
	var conflict *api.ConflictError
	if _, err := k.m.Grant(admin, api.Tuple{Object: "site:s1", Relation: api.RoleEditor, Subject: "user:" + adminID.ID}); !errors.As(err, &conflict) {
		t.Fatalf("granting yourself: %v", err)
	}
	// Nor can they join a group to get round that.
	if _, err := k.m.Grant(admin, api.Tuple{Object: "group:ops", Relation: api.RelMember, Subject: "user:" + adminID.ID}); !errors.As(err, &conflict) {
		t.Fatalf("joining a group yourself: %v", err)
	}
	if err := k.m.DemoRelate(t.Context(), []api.Tuple{{Object: "group:ops", Relation: api.RelMember, Subject: "user:" + adminID.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Grant(admin, api.Tuple{Object: "site:s1", Relation: api.RoleEditor, Subject: "group:ops#member"}); !errors.As(err, &conflict) {
		t.Fatalf("granting a group you are in: %v", err)
	}
	if _, err := k.m.Grant(raj, api.Tuple{Object: "site:s1", Relation: api.RoleAdministrator, Subject: "user:" + rajID}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("a non-administrator grants: %v", err)
	}
	// Administering one site is not administering access.
	k.grant(t, admin, "site:s1", api.RoleAdministrator, "user:"+rajID)
	if _, err := k.m.Grant(raj, api.Tuple{Object: "site:s1", Relation: api.RoleEditor, Subject: "user:" + adminID.ID}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("a site administrator grants: %v", err)
	}
	for _, bad := range []api.Tuple{
		{Object: "site:s1", Relation: "nonsense", Subject: "user:" + rajID},
		{Object: "site:s1", Relation: api.RoleEditor, Subject: "user:usr_nobody"},
		{Object: "site:s1", Relation: api.RoleEditor, Subject: "application:tok_nobody"},
		{Object: "site:s1", Relation: api.RelParent, Subject: api.OrganisationObject},
		{Object: "site:s1", Relation: api.RoleEditor, Subject: "user:" + rajID},
	} {
		_, err := k.m.Grant(admin, bad)
		if bad.Relation == api.RoleEditor && strings.HasSuffix(bad.Subject, rajID) {
			k.grant(t, admin, "site:s2", api.RoleEditor, "user:"+rajID)
			_, err = k.m.Grant(admin, api.Tuple{Object: "site:s2", Relation: api.RoleEditor, Subject: "user:" + rajID})
			if !errors.As(err, &conflict) {
				t.Fatalf("granting twice: %v", err)
			}
			continue
		}
		if !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("grant %+v: %v", bad, err)
		}
	}
}

func testAccessLastAdmin(t *testing.T, k *kit) {
	admin, _, rajID := k.estate(t)
	adminID, _ := api.PrincipalFrom(admin)
	own := api.Tuple{Object: api.OrganisationObject, Relation: api.RoleAdministrator, Subject: "user:" + adminID.ID}
	var conflict *api.ConflictError
	if err := k.m.Revoke(admin, own); !errors.As(err, &conflict) {
		t.Fatalf("removing the last administrator: %v", err)
	}
	if err := k.m.Revoke(admin, api.Tuple{Object: "site:s1", Relation: api.RelParent, Subject: api.OrganisationObject}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("revoking a parent: %v", err)
	}
	if err := k.m.Revoke(admin, api.Tuple{Object: "site:s1", Relation: api.RoleViewer, Subject: "user:" + rajID}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("revoking nothing: %v", err)
	}
	k.grant(t, admin, api.OrganisationObject, api.RoleAdministrator, "user:"+rajID)
	if err := k.m.Revoke(admin, own); err != nil {
		t.Fatalf("removing one of two administrators: %v", err)
	}
	// What someone holds is read at each request, so their next one is refused.
	again, err := k.m.SignIn(t.Context(), api.Credentials{Email: "ada@example.com", Password: adminPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Relationships(api.WithPrincipal(t.Context(), again.Principal), api.TupleQuery{}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("the removed administrator still administers: %v", err)
	}
}

// testAccessAgreement checks that the two ways of answering agree: Cedar's
// decision for each subject, capability and object, and the graph's lists
// of what a subject reaches and who reaches an object.
func testAccessAgreement(t *testing.T, k *kit) {
	admin, _, rajID := k.estate(t)
	_, miaS := k.invite(t, admin, "mia@example.com")
	mia := miaS.Principal.ID
	soon := k.clock().Add(time.Hour)
	k.grant(t, admin, "floor:f1", api.RoleEditor, "user:"+rajID)
	k.grant(t, admin, "group:g", api.RelMember, "user:"+mia)
	k.grant(t, admin, "site:s2", api.RoleViewer, "group:g#member")
	if _, err := k.m.Grant(admin, api.Tuple{Object: "building:b1", Relation: api.RoleReviewer, Subject: "user:" + mia, ValidUntil: &soon}); err != nil {
		t.Fatal(err)
	}
	subjects := []string{"user:" + rajID, "user:" + mia, "group:g#member"}
	objects := []string{api.OrganisationObject, "site:s1", "site:s2", "building:b1", "building:b2", "floor:f1", "floor:f2", "plan:p1", "plan:p2"}
	for _, c := range api.Capabilities {
		for _, s := range subjects {
			what, err := k.m.WhatCan(admin, s, c)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range objects {
				d, err := k.m.Explain(admin, s, c, o)
				if err != nil {
					t.Fatal(err)
				}
				listed := slices.ContainsFunc(what, func(r api.Reach) bool { return r.Object == o })
				if d.Allowed != listed {
					t.Fatalf("%s %s %s: check %v, list objects %v", s, c, o, d.Allowed, listed)
				}
				who, err := k.m.WhoCan(admin, o, c)
				if err != nil {
					t.Fatal(err)
				}
				if in := slices.ContainsFunc(who, func(r api.Reach) bool { return r.Subject == s }); in != d.Allowed {
					t.Fatalf("%s %s %s: check %v, list subjects %v", s, c, o, d.Allowed, in)
				}
			}
		}
	}
}

func testAccessAdmin(t *testing.T, k *kit) {
	admin, raj, rajID := k.estate(t)
	schema, err := k.m.Schema(admin)
	if err != nil || schema.Version != 1 || !strings.Contains(schema.Cedar, `@id("owner-edits-own-draft")`) || len(schema.Types) != 6 {
		t.Fatalf("schema %+v %v", schema.Types, err)
	}
	if _, err := k.m.Schema(raj); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("schema for a non-administrator: %v", err)
	}
	k.grant(t, admin, "site:s1", api.RoleViewer, "user:"+rajID)
	got, err := k.m.Relationships(admin, api.TupleQuery{Subject: "user:" + rajID})
	if err != nil || len(got) != 1 || got[0].Origin != api.OriginDirect || got[0].CreatedBy == "" {
		t.Fatalf("relationships %+v %v", got, err)
	}
	if got, _ := k.m.Relationships(admin, api.TupleQuery{Object: "site:s1", Relation: api.RelParent}); len(got) != 1 {
		t.Fatalf("parent of s1 %+v", got)
	}
	for _, bad := range []func() error{
		func() error { _, err := k.m.Explain(admin, "user:"+rajID, "nonsense", "site:s1"); return err },
		func() error { _, err := k.m.Explain(admin, "nobody", api.PlansView, "site:s1"); return err },
		func() error { _, err := k.m.Explain(admin, "user:"+rajID, api.PlansView, "nowhere"); return err },
		func() error { _, err := k.m.WhatCan(admin, "user:"+rajID, "nonsense"); return err },
		func() error { _, err := k.m.WhoCan(admin, "site:s1", "nonsense"); return err },
		func() error {
			return k.m.SyncParents(admin, []api.Tuple{{Object: "site:s1", Relation: api.RoleViewer, Subject: "x:y"}})
		},
	} {
		if err := bad(); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("bad question: %v", err)
		}
	}
	for _, refused := range []func() error{
		func() error { _, err := k.m.Explain(raj, "user:"+rajID, api.PlansView, "site:s1"); return err },
		func() error { _, err := k.m.WhatCan(raj, "user:"+rajID, api.PlansView); return err },
		func() error { _, err := k.m.WhoCan(raj, "site:s1", api.PlansView); return err },
		func() error { return k.m.Revoke(raj, api.Tuple{}) },
	} {
		if err := refused(); !errors.Is(err, api.ErrForbidden) {
			t.Fatalf("a non-administrator asked: %v", err)
		}
	}
	if _, err := k.m.For(t.Context()); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("checker without a principal: %v", err)
	}
	if _, err := k.m.MyAccess(t.Context()); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("my access without a principal: %v", err)
	}
	// An application's capabilities are relationships with the
	// organisation, and go when the token does.
	issued, err := k.m.CreateApplicationToken(admin, api.TokenInput{Name: "importer", Capabilities: []api.Capability{api.PlansEdit}, ExpiresIn: 30 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	app, err := k.m.Token(t.Context(), issued.Secret)
	if err != nil || !app.Has(api.PlansEdit) || app.Has(api.PlansReview) {
		t.Fatalf("application %+v %v", app, err)
	}
	k.grant(t, admin, "site:s1", api.RoleViewer, "application:"+issued.Token.ID)
	if err := k.m.RevokeApplicationToken(admin, issued.Token.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := k.m.Relationships(admin, api.TupleQuery{Subject: "application:" + issued.Token.ID}); len(got) != 0 {
		t.Fatalf("a revoked application keeps relationships %+v", got)
	}
}

func testAccessDemo(t *testing.T, k *kit) {
	admin, _, _ := k.estate(t)
	people := []identity.DemoPerson{{Name: "Priya", Email: "priya@example.com", Password: "a long enough password"}}
	ids, err := k.m.DemoPeople(t.Context(), people)
	if err != nil || ids["priya@example.com"] == "" {
		t.Fatalf("demo people %v %v", ids, err)
	}
	again, err := k.m.DemoPeople(t.Context(), people)
	if err != nil || again["priya@example.com"] != ids["priya@example.com"] {
		t.Fatalf("demo people again %v %v", again, err)
	}
	if _, err := k.m.DemoPeople(t.Context(), []identity.DemoPerson{{Name: "Short", Email: "short@example.com", Password: "short"}}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("short password: %v", err)
	}
	priya := "user:" + ids["priya@example.com"]
	until := k.clock().Add(time.Hour)
	tuples := []api.Tuple{{Object: "site:s1", Relation: api.RoleReviewer, Subject: priya, ValidUntil: &until}}
	for range 2 {
		if err := k.m.DemoRelate(t.Context(), tuples); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.m.DemoRelate(t.Context(), []api.Tuple{{Object: "site:s1", Relation: "nonsense", Subject: priya}}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("demo nonsense: %v", err)
	}
	if err := k.m.DemoOwn(t.Context(), ids["priya@example.com"], "plan:draft"); err != nil {
		t.Fatal(err)
	}
	if got, _ := k.m.Relationships(admin, api.TupleQuery{Subject: priya}); len(got) != 2 {
		t.Fatalf("demo relationships %+v", got)
	}
}
