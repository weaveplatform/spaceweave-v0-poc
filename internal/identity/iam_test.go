package identity_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

const (
	readPlans = `{"Version":"2026-12-01","Statement":[{"Sid":"Read","Effect":"Allow","Action":["floorplans:Get*","floorplans:List*"],"Resource":"*"}]}`
	editPlans = `{"Version":"2026-12-01","Statement":[{"Sid":"Edit","Effect":"Allow","Action":"floorplans:*","Resource":"*"}]}`
	denyAll   = `{"Version":"2026-12-01","Statement":[{"Sid":"All","Effect":"Allow","Action":"*","Resource":"*"},` +
		`{"Sid":"NoDelete","Effect":"Deny","Action":"floorplans:DeleteFloorPlan","Resource":"*"}]}`
)

var (
	plan   = kernel.SRN("srn:spaceweave:floorplans::plan/p1")
	london = kernel.SRN("srn:spaceweave:places::site/lon")
)

func tree(context.Context) (kernel.PlaceTree, error) {
	return kernel.PlaceTree{Parent: map[kernel.Place]kernel.Place{{Kind: kernel.PlaceSite, ID: "lon"}: kernel.Organisation}}, nil
}

func iamSuite() map[string]func(*testing.T, *kit) {
	return map[string]func(*testing.T, *kit){
		"iam policies":    testPolicies,
		"iam attachments": testAttachments,
		"iam guardrails":  testGuardrails,
		"iam simulator":   testSimulator,
		"group members":   testMembers,
	}
}

func is(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: %v, want %v", what, err, want)
	}
}

func ok(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func testPolicies(t *testing.T, k *kit) {
	admin := k.setUp(t)
	_, viewerSession := k.invite(t, admin, "v@example.com", api.RoleViewer)
	viewer := api.WithPrincipal(t.Context(), viewerSession.Principal)

	all, err := k.m.Policies(admin, api.PolicyQuery{})
	ok(t, "list", err)
	if len(all) < 8 || all[0].Name != "AdministratorAccess" || all[0].Type != api.PolicySpaceweave || all[0].AttachmentCount != 1 {
		t.Fatalf("managed %+v", all[0])
	}
	_, err = k.m.Policies(viewer, api.PolicyQuery{})
	is(t, "viewer lists", err, api.ErrForbidden)

	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "bad name!", Document: readPlans})
	is(t, "bad name", err, api.ErrInvalid)
	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "ReadOnlyAccess", Document: readPlans})
	is(t, "managed name", err, api.ErrInvalid)
	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "X", Kind: "boundary", Document: readPlans})
	is(t, "kind", err, api.ErrInvalid)
	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "X", Description: strings.Repeat("d", 1001), Document: readPlans})
	is(t, "description", err, api.ErrInvalid)
	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "X", Document: `{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"floorplans:Nope","Resource":"*"}]}`})
	if !errors.Is(err, api.ErrInvalid) || !strings.Contains(err.Error(), "floorplans:Nope") {
		t.Fatalf("unknown action: %v", err)
	}
	p, err := k.m.CreatePolicy(admin, api.PolicyInput{Name: "Readers", Description: "Reads plans", Document: readPlans})
	ok(t, "create", err)
	if p.SRN != "srn:spaceweave:identity::policy/Readers" || p.DefaultVersion != "v1" || p.Type != api.PolicyCustomer {
		t.Fatalf("created %+v", p)
	}
	_, err = k.m.CreatePolicy(admin, api.PolicyInput{Name: "readers", Document: readPlans})
	is(t, "duplicate", err, api.ErrConflict)

	customer, err := k.m.Policies(admin, api.PolicyQuery{Type: api.PolicyCustomer})
	ok(t, "customer", err)
	if len(customer) != 1 {
		t.Fatalf("customer %+v", customer)
	}
	guards, err := k.m.Policies(admin, api.PolicyQuery{Type: api.PolicySpaceweave, Kind: kernel.KindGuardrail})
	ok(t, "guardrails", err)
	if len(guards) != 1 || guards[0].Name != "FullAccessGuardrail" {
		t.Fatalf("guardrails %+v", guards)
	}

	// Versions: up to five, one default; set-default rolls back.
	for i := 0; i < 4; i++ {
		v, err := k.m.CreatePolicyVersion(admin, "Readers", editPlans, i == 0)
		ok(t, "version", err)
		if v.Version != "v"+string(rune('2'+i)) || v.IsDefault != (i == 0) {
			t.Fatalf("version %+v", v)
		}
	}
	_, err = k.m.CreatePolicyVersion(admin, "Readers", editPlans, false)
	is(t, "sixth", err, api.ErrConflict)
	_, err = k.m.CreatePolicyVersion(admin, "Readers", "{", false)
	is(t, "bad document", err, api.ErrInvalid)
	_, err = k.m.CreatePolicyVersion(admin, "ReadOnlyAccess", editPlans, false)
	is(t, "managed version", err, api.ErrConflict)
	vs, err := k.m.PolicyVersions(admin, "Readers")
	ok(t, "versions", err)
	if len(vs) != 5 || vs[0].Version != "v5" || !vs[3].IsDefault {
		t.Fatalf("versions %+v", vs)
	}
	is(t, "delete default", k.m.DeletePolicyVersion(admin, "Readers", "v2"), api.ErrConflict)
	is(t, "delete bad", k.m.DeletePolicyVersion(admin, "Readers", "two"), api.ErrNotFound)
	ok(t, "delete v5", k.m.DeletePolicyVersion(admin, "Readers", "v5"))
	is(t, "delete gone", k.m.DeletePolicyVersion(admin, "Readers", "v5"), api.ErrNotFound)
	rolled, err := k.m.SetDefaultPolicyVersion(admin, "Readers", "v1")
	ok(t, "rollback", err)
	if rolled.DefaultVersion != "v1" || !strings.Contains(rolled.Document, "floorplans:Get*") {
		t.Fatalf("rolled back %+v", rolled)
	}
	_, err = k.m.SetDefaultPolicyVersion(admin, "Readers", "v9")
	is(t, "no v9", err, api.ErrNotFound)
	_, err = k.m.SetDefaultPolicyVersion(admin, "Readers", "x")
	is(t, "bad version", err, api.ErrNotFound)
	v, err := k.m.PolicyVersion(admin, "Readers", "v3")
	ok(t, "v3", err)
	if v.IsDefault || !strings.Contains(v.Document, "floorplans:*") {
		t.Fatalf("v3 %+v", v)
	}
	_, err = k.m.PolicyVersion(admin, "Readers", "v8")
	is(t, "v8", err, api.ErrNotFound)
	mv, err := k.m.PolicyVersions(admin, "AdministratorAccess")
	if err != nil || len(mv) != 1 || !mv[0].IsDefault {
		t.Fatalf("managed versions %+v %v", mv, err)
	}
	got, err := k.m.Policy(admin, "AdministratorAccess")
	if err != nil || got.SRN != "srn:spaceweave:identity:spaceweave:policy/AdministratorAccess" {
		t.Fatalf("managed %+v %v", got, err)
	}
	_, err = k.m.Policy(admin, "Nope")
	is(t, "no policy", err, api.ErrNotFound)

	// Validation, as Access Analyzer.
	fs, err := k.m.ValidatePolicy(admin, `{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"*","Resource":"*"}]}`, "")
	if err != nil || len(fs) != 1 || fs[0].Code != "FULL_ACCESS" || fs[0].Severity != "SECURITY_WARNING" {
		t.Fatalf("findings %+v %v", fs, err)
	}
	_, err = k.m.ValidatePolicy(viewer, readPlans, "")
	is(t, "viewer validates", err, api.ErrForbidden)

	// Delete refuses while attached.
	ok(t, "attach", k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: api.RoleViewer}, "Readers"))
	es, err := k.m.PolicyEntities(admin, "Readers")
	if err != nil || len(es) != 1 || es[0].Name != "Viewer" || es[0].As != "permissions" {
		t.Fatalf("entities %+v %v", es, err)
	}
	is(t, "delete attached", k.m.DeletePolicy(admin, "Readers"), api.ErrConflict)
	ok(t, "detach", k.m.DetachPolicy(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: api.RoleViewer}, "Readers"))
	is(t, "delete managed", k.m.DeletePolicy(admin, "ReadOnlyAccess"), api.ErrConflict)
	ok(t, "delete", k.m.DeletePolicy(admin, "Readers"))
	is(t, "delete gone", k.m.DeletePolicy(admin, "Readers"), api.ErrNotFound)
	es, err = k.m.PolicyEntities(admin, "ViewOnlyAccess")
	if err != nil || len(es) != 1 || es[0].Principal.ID != api.RoleViewer {
		t.Fatalf("built-in entities %+v %v", es, err)
	}
	_, err = k.m.PolicyEntities(admin, "Readers")
	is(t, "entities gone", err, api.ErrNotFound)
}

func testAttachments(t *testing.T, k *kit) {
	admin := k.setUp(t)
	k.m.UsePlaces(tree)
	ctx, s := k.invite(t, admin, "raj@example.com")
	raj := api.PrincipalRef{Type: api.PrincipalUser, ID: s.Principal.ID}
	if s.Principal.May(kernel.GetFloorPlan) {
		t.Fatal("no policy, yet allowed")
	}
	_, err := k.m.MyTokens(ctx)
	is(t, "no own tokens", err, api.ErrForbidden)

	is(t, "attach unknown", k.m.AttachPolicy(admin, raj, "Nope"), api.ErrInvalid)
	is(t, "attach guardrail", k.m.AttachPolicy(admin, raj, "FullAccessGuardrail"), api.ErrInvalid)
	is(t, "attach to nobody", k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_nobody"}, "ReadOnlyAccess"), api.ErrNotFound)
	is(t, "attach to a thing", k.m.AttachPolicy(admin, api.PrincipalRef{Type: "thing", ID: "x"}, "ReadOnlyAccess"), api.ErrNotFound)
	ok(t, "attach", k.m.AttachPolicy(admin, raj, "FloorPlansFullAccess"))
	ok(t, "attach again", k.m.AttachPolicy(admin, raj, "FloorPlansFullAccess"))
	_, err = k.m.PutInlinePolicy(admin, raj, "no spaces", readPlans)
	is(t, "bad name", err, api.ErrInvalid)
	_, err = k.m.PutInlinePolicy(admin, raj, "Mine", `{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"x:Y","Resource":"*"}]}`)
	is(t, "bad inline", err, api.ErrInvalid)
	in, err := k.m.PutInlinePolicy(admin, raj, "OwnTokens",
		`{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"identity:*PersonalToken*","Resource":"srn:spaceweave:identity::user/${sw:PrincipalId}"}]}`)
	if err != nil || in.Name != "OwnTokens" {
		t.Fatalf("inline %+v %v", in, err)
	}
	ok(t, "boundary", k.m.PutBoundary(admin, raj, "ReadOnlyAccess"))
	is(t, "group boundary", k.m.PutBoundary(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: "editor"}, "ReadOnlyAccess"), api.ErrInvalid)
	is(t, "group boundary off", k.m.DeleteBoundary(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: "editor"}), api.ErrInvalid)

	perms, err := k.m.Permissions(admin, raj)
	ok(t, "permissions", err)
	if len(perms.Attached) != 1 || perms.Attached[0].Name != "FloorPlansFullAccess" || perms.Attached[0].Via != "direct" ||
		len(perms.Inline) != 1 || perms.Boundary == nil || perms.Boundary.Name != "ReadOnlyAccess" || perms.SRN != raj.SRN() {
		t.Fatalf("permissions %+v", perms)
	}

	// Signed in again, the boundary narrows the attached policy to reads.
	p, err := k.m.Session(t.Context(), s.Secret)
	ok(t, "session", err)
	ctx = api.WithPrincipal(t.Context(), p)
	d, err := k.m.Authorize(ctx, kernel.UpdateFloorPlan, plan)
	if err != nil || d.Outcome != kernel.ImplicitDeny || !d.Reasons[0].Ceiling {
		t.Fatalf("bounded update %+v %v", d, err)
	}
	d, err = k.m.Authorize(ctx, kernel.GetFloorPlan, plan)
	if err != nil || !d.Allowed() {
		t.Fatalf("bounded read %+v %v", d, err)
	}
	_, err = k.m.MyTokens(ctx)
	ok(t, "own tokens: ListPersonalTokens is a List action, which the boundary allows", err)
	allowed, err := k.m.Allowed(ctx, plan, []kernel.Action{kernel.GetFloorPlan, kernel.DeleteFloorPlan})
	if err != nil || !slices.Equal(allowed, []kernel.Action{kernel.GetFloorPlan}) {
		t.Fatalf("allowed %v %v", allowed, err)
	}
	k.advance(2 * time.Minute)
	if _, err := k.m.Authorize(ctx, kernel.GetFloorPlan, plan); err != nil {
		t.Fatal(err)
	}
	seen, err := k.m.LastAccessed(admin, raj)
	if err != nil || len(seen) < 2 || seen[0].Service == "" {
		t.Fatalf("last accessed %+v %v", seen, err)
	}
	_, err = k.m.LastAccessed(ctx, raj)
	is(t, "raj reads advisor", err, api.ErrForbidden)

	ok(t, "boundary off", k.m.DeleteBoundary(admin, raj))
	is(t, "boundary gone", k.m.DeleteBoundary(admin, raj), api.ErrNotFound)
	ok(t, "inline off", k.m.DeleteInlinePolicy(admin, raj, "OwnTokens"))
	is(t, "inline gone", k.m.DeleteInlinePolicy(admin, raj, "OwnTokens"), api.ErrNotFound)
	ok(t, "detach", k.m.DetachPolicy(admin, raj, "FloorPlansFullAccess"))
	is(t, "detach gone", k.m.DetachPolicy(admin, raj, "FloorPlansFullAccess"), api.ErrNotFound)
	is(t, "detach built in", k.m.DetachPolicy(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: "administrator"}, "AdministratorAccess"), api.ErrConflict)

	// Groups: a custom group's attached and inline policies reach its
	// members; an application token holds policies of its own.
	g, err := k.m.CreateRole(admin, api.RoleInput{Name: "Leads"})
	ok(t, "group", err)
	gref := api.PrincipalRef{Type: api.PrincipalGroup, ID: g.ID}
	ok(t, "attach group", k.m.AttachPolicy(admin, gref, "ViewOnlyAccess"))
	_, err = k.m.PutInlinePolicy(admin, gref, "Extra", readPlans)
	ok(t, "group inline", err)
	_, err = k.m.PutInlinePolicy(admin, gref, "Approve", `{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"floorplans:ApproveFloorPlan","Resource":"*"}]}`)
	ok(t, "group inline approve", err)
	gp, err := k.m.Permissions(admin, gref)
	if err != nil || len(gp.Attached) != 1 || len(gp.Inline) != 2 || gp.Attached[0].Via != "direct" {
		t.Fatalf("group permissions %+v %v", gp, err)
	}
	_, s2 := k.invite(t, admin, "lead@example.com", g.ID)
	lp, err := k.m.Permissions(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: s2.Principal.ID})
	if err != nil || len(lp.Attached) != 1 || lp.Attached[0].Via != "group:"+g.ID || len(lp.Inline) != 2 || !s2.Principal.May(kernel.ApproveFloorPlan) {
		t.Fatalf("member permissions %+v %v", lp, err)
	}
	app, err := k.m.CreateApplicationToken(admin, api.TokenInput{Name: "Kiosk"})
	ok(t, "token", err)
	tref := api.PrincipalRef{Type: api.PrincipalToken, ID: app.Token.ID}
	ok(t, "token attach", k.m.AttachPolicy(admin, tref, "ReadOnlyAccess"))
	tp, err := k.m.Token(t.Context(), app.Secret)
	if err != nil || !tp.May(kernel.GetFloorPlan) || tp.May(kernel.UpdateFloorPlan) {
		t.Fatalf("token principal %+v %v", tp, err)
	}
	tperm, err := k.m.Permissions(admin, tref)
	if err != nil || tperm.Name != "Kiosk" || len(tperm.Attached) != 1 {
		t.Fatalf("token permissions %+v %v", tperm, err)
	}
	es, err := k.m.PolicyEntities(admin, "ReadOnlyAccess")
	if err != nil || len(es) != 1 || es[0].Name != "Kiosk" {
		t.Fatalf("entities %+v %v", es, err)
	}
	// Revoking the token and deleting the group take their policies with them.
	ok(t, "revoke", k.m.RevokeApplicationToken(admin, app.Token.ID))
	ok(t, "disable lead", func() error {
		u, err := k.m.User(admin, s2.Principal.ID)
		if err != nil {
			return err
		}
		none := []string{api.RoleViewer}
		_, err = k.m.UpdateUser(admin, u.ID, u.Version, api.UserUpdate{Roles: &none})
		return err
	}())
	ok(t, "delete group", k.m.DeleteRole(admin, g.ID, g.Version))
	if es, err := k.m.PolicyEntities(admin, "ReadOnlyAccess"); err != nil || len(es) != 0 {
		t.Fatalf("ReadOnlyAccess entities after the token went %+v %v", es, err)
	}
	if es, err := k.m.PolicyEntities(admin, "ViewOnlyAccess"); err != nil || len(es) != 1 || es[0].Principal.ID != api.RoleViewer {
		t.Fatalf("ViewOnlyAccess entities after the group went %+v %v", es, err)
	}
	_, err = k.m.Permissions(admin, api.PrincipalRef{Type: api.PrincipalToken, ID: "tok_nobody"})
	is(t, "no token", err, api.ErrNotFound)
	_, err = k.m.Permissions(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: "nobody"})
	is(t, "no group", err, api.ErrNotFound)
}

func testGuardrails(t *testing.T, k *kit) {
	admin := k.setUp(t)
	k.m.UsePlaces(tree)
	_, err := k.m.CreatePolicy(admin, api.PolicyInput{Name: "NoDelete", Kind: kernel.KindGuardrail, Document: denyAll})
	ok(t, "guardrail policy", err)
	_, err = k.m.AttachGuardrail(admin, "NoDelete", "srn:spaceweave:places::site/nowhere")
	is(t, "bad target", err, api.ErrInvalid)
	_, err = k.m.AttachGuardrail(admin, "ReadOnlyAccess", london)
	is(t, "identity policy as guardrail", err, api.ErrInvalid)
	g, err := k.m.AttachGuardrail(admin, "NoDelete", kernel.OrganisationSRN)
	if err != nil || g.TargetName != "Organisation" {
		t.Fatalf("attach %+v %v", g, err)
	}
	_, err = k.m.AttachGuardrail(admin, "FullAccessGuardrail", london)
	ok(t, "site guardrail", err)
	gs, err := k.m.Guardrails(admin)
	if err != nil || len(gs) != 2 {
		t.Fatalf("guardrails %+v %v", gs, err)
	}
	// Even the administrator is held by a guardrail, as by an SCP.
	d, err := k.m.Authorize(admin, kernel.DeleteFloorPlan, plan)
	if err != nil || d.Outcome != kernel.ExplicitDeny || d.Reasons[0].Sid != "NoDelete" {
		t.Fatalf("admin delete %+v %v", d, err)
	}
	es, err := k.m.PolicyEntities(admin, "NoDelete")
	if err != nil || len(es) != 1 || es[0].As != "guardrail" || es[0].Target != kernel.OrganisationSRN {
		t.Fatalf("entities %+v %v", es, err)
	}
	is(t, "delete attached", k.m.DeletePolicy(admin, "NoDelete"), api.ErrConflict)
	ok(t, "detach", k.m.DetachGuardrail(admin, "NoDelete", kernel.OrganisationSRN))
	is(t, "detach gone", k.m.DetachGuardrail(admin, "NoDelete", kernel.OrganisationSRN), api.ErrNotFound)
	if d, _ := k.m.Authorize(admin, kernel.DeleteFloorPlan, plan); !d.Allowed() {
		t.Fatalf("after detach %+v", d)
	}
	viewerCtx, _ := k.invite(t, admin, "v@example.com", api.RoleViewer)
	_, err = k.m.Guardrails(viewerCtx)
	is(t, "viewer lists guardrails", err, api.ErrForbidden)
}

func testSimulator(t *testing.T, k *kit) {
	admin := k.setUp(t)
	_, s := k.invite(t, admin, "mia@example.com", api.RoleViewer)
	mia := api.PrincipalRef{Type: api.PrincipalUser, ID: s.Principal.ID}
	_, err := k.m.PutInlinePolicy(admin, mia, "Review", `{"Version":"2026-12-01","Statement":[{"Sid":"Until","Effect":"Allow",
		"Action":"floorplans:ApproveFloorPlan","Resource":"*","Condition":{"DateLessThan":{"sw:CurrentTime":"2026-12-01T11:00:00Z"}}}]}`)
	ok(t, "inline", err)
	out, err := k.m.Simulate(admin, api.SimulationInput{
		Principal: mia, Actions: []string{"floorplans:Approve*", "floorplans:GetFloorPlan"},
		Resources: []string{string(plan)},
	})
	ok(t, "simulate", err)
	if len(out.Results) != 2 || out.Results[1].Action != kernel.ApproveFloorPlan || !out.Results[1].Decision.Allowed() ||
		out.Results[1].Decision.Reasons[0].Policy != "Review" ||
		!strings.Contains(out.Cedar["floorplans:ApproveFloorPlan"], "context.now") {
		t.Fatalf("simulation %+v", out)
	}
	later, err := k.m.Simulate(admin, api.SimulationInput{
		Principal: mia, Actions: []string{"floorplans:ApproveFloorPlan"},
		Resources: []string{string(plan)}, CurrentTime: k.clock().Add(3 * time.Hour),
	})
	if err != nil || later.Results[0].Decision.Outcome != kernel.ImplicitDeny {
		t.Fatalf("later %+v %v", later, err)
	}
	group, err := k.m.Simulate(admin, api.SimulationInput{
		Principal: api.PrincipalRef{Type: api.PrincipalGroup, ID: "editor"},
		Actions:   []string{"floorplans:DeleteFloorPlan"},
	})
	if err != nil || !group.Results[0].Decision.Allowed() || group.Results[0].Resource != "*" {
		t.Fatalf("group %+v %v", group, err)
	}
	app, err := k.m.CreateApplicationToken(admin, api.TokenInput{Name: "Kiosk"})
	ok(t, "token", err)
	ok(t, "token policy", k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalToken, ID: app.Token.ID}, "ReadOnlyAccess"))
	tok, err := k.m.Simulate(admin, api.SimulationInput{
		Principal: api.PrincipalRef{Type: api.PrincipalToken, ID: app.Token.ID},
		Actions:   []string{"floorplans:GetFloorPlan"}, AuthMethod: "session",
	})
	if err != nil || !tok.Results[0].Decision.Allowed() {
		t.Fatalf("token %+v %v", tok, err)
	}
	for _, in := range []api.SimulationInput{
		{Principal: api.PrincipalRef{Type: "thing", ID: "x"}, Actions: []string{"*"}},
		{Principal: mia, Actions: []string{"nope:Nope"}},
		{Principal: mia, Actions: []string{"*"}, Resources: []string{"not an srn"}},
		{Principal: mia, Actions: []string{"*"}, Resources: slices.Repeat([]string{string(plan)}, 10)},
	} {
		_, err := k.m.Simulate(admin, in)
		is(t, "bad simulation", err, api.ErrInvalid)
	}
	_, err = k.m.Simulate(admin, api.SimulationInput{Principal: api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_nobody"}, Actions: []string{"*"}})
	is(t, "nobody", err, api.ErrNotFound)
	_, err = k.m.Simulate(admin, api.SimulationInput{Principal: api.PrincipalRef{Type: api.PrincipalToken, ID: "tok_nobody"}, Actions: []string{"*"}})
	is(t, "no token", err, api.ErrNotFound)
	_, err = k.m.Simulate(api.WithPrincipal(t.Context(), s.Principal), api.SimulationInput{Principal: mia, Actions: []string{"*"}})
	is(t, "mia simulates", err, api.ErrForbidden)
}

func testMembers(t *testing.T, k *kit) {
	admin := k.setUp(t)
	bob, _ := k.invite(t, admin, "bob@example.com", api.RoleEditor)
	k.invite(t, admin, "cat@example.com")
	bobID, catID := k.user(t, admin, "bob@example.com").ID, k.user(t, admin, "cat@example.com").ID
	adaID := k.user(t, admin, "ada@example.com").ID

	g, err := k.m.CreateRole(admin, api.RoleInput{Name: "Leads", Description: "Run the floors"})
	ok(t, "group", err)
	if g.SRN == "" || g.MemberCount != 0 {
		t.Fatalf("new group %+v", g)
	}
	ms, err := k.m.Members(admin, g.ID)
	if err != nil || len(ms) != 0 {
		t.Fatalf("no members %+v %v", ms, err)
	}
	_, err = k.m.Members(admin, "nope")
	is(t, "members of nothing", err, api.ErrNotFound)

	// Several at once; a repeat and someone already in it change nothing.
	ms, err = k.m.AddMembers(admin, g.ID, []string{catID, bobID, catID})
	if err != nil || len(ms) != 2 || ms[0].ID != bobID || ms[0].AddedAt == nil || ms[1].Status != api.StatusActive {
		t.Fatalf("add %+v %v", ms, err)
	}
	ms, err = k.m.AddMembers(admin, g.ID, []string{bobID})
	if err != nil || len(ms) != 2 {
		t.Fatalf("add again %+v %v", ms, err)
	}
	_, err = k.m.AddMembers(admin, g.ID, nil)
	is(t, "add nobody", err, api.ErrInvalid)
	_, err = k.m.AddMembers(admin, g.ID, make([]string, identity.MaxAddMembers+1))
	is(t, "add too many", err, api.ErrInvalid)
	_, err = k.m.AddMembers(admin, g.ID, []string{"usr_nobody"})
	is(t, "add unknown", err, api.ErrInvalid)
	_, err = k.m.AddMembers(admin, "nope", []string{bobID})
	is(t, "add to nothing", err, api.ErrNotFound)
	_, err = k.m.AddMembers(bob, g.ID, []string{bobID})
	is(t, "editor adds", err, api.ErrForbidden)
	if u := k.user(t, admin, "bob@example.com"); !slices.Equal(u.Roles, []string{api.RoleEditor, g.ID}) {
		t.Fatalf("bob's groups %v", u.Roles)
	}

	// The list counts members and names the attached policies.
	ok(t, "attach", k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: g.ID}, "ViewOnlyAccess"))
	gs, err := k.m.Roles(admin)
	i := slices.IndexFunc(gs, func(r api.Role) bool { return r.ID == g.ID })
	if err != nil || i < 0 || gs[i].MemberCount != 2 || !slices.Equal(gs[i].Policies, []string{"ViewOnlyAccess"}) ||
		gs[0].MemberCount != 1 || !slices.Equal(gs[0].Policies, []string{"AdministratorAccess"}) {
		t.Fatalf("groups %+v %v", gs, err)
	}

	// The group's access advisor: what members did that its policies allow.
	for _, act := range []kernel.Action{kernel.GetFloorPlan, kernel.UpdateFloorPlan} {
		if d, err := k.m.Authorize(bob, act, plan); err != nil || !d.Allowed() {
			t.Fatalf("bob %s: %+v %v", act, d, err)
		}
	}
	seen, err := k.m.LastAccessed(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: g.ID})
	if err != nil || len(seen) != 1 || seen[0].Action != kernel.GetFloorPlan {
		t.Fatalf("group advisor %+v %v", seen, err)
	}
	_, err = k.m.LastAccessed(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: "nope"})
	is(t, "advisor of nothing", err, api.ErrNotFound)

	// Changing someone's groups keeps when they joined the ones they keep.
	before := ms[0].AddedAt
	k.advance(time.Hour)
	u := k.user(t, admin, "bob@example.com")
	roles := []string{g.ID}
	if _, err := k.m.UpdateUser(admin, u.ID, u.Version, api.UserUpdate{Roles: &roles}); err != nil {
		t.Fatal(err)
	}
	ms, _ = k.m.Members(admin, g.ID)
	if !ms[0].AddedAt.Equal(*before) {
		t.Fatalf("joined %v, was %v", ms[0].AddedAt, before)
	}

	ok(t, "remove", k.m.RemoveMember(admin, g.ID, catID))
	is(t, "remove again", k.m.RemoveMember(admin, g.ID, catID), api.ErrNotFound)
	is(t, "remove nobody", k.m.RemoveMember(admin, g.ID, "usr_nobody"), api.ErrNotFound)
	is(t, "remove from nothing", k.m.RemoveMember(admin, "nope", catID), api.ErrNotFound)
	is(t, "editor removes", k.m.RemoveMember(bob, g.ID, bobID), api.ErrForbidden)

	// Someone must always be able to manage access.
	err = k.m.RemoveMember(admin, api.RoleAdministrator, adaID)
	is(t, "last administrator", err, api.ErrConflict)
	if !strings.Contains(err.Error(), "last active administrator") {
		t.Fatalf("message %q", err)
	}
	_, err = k.m.AddMembers(admin, api.RoleAdministrator, []string{catID})
	ok(t, "second administrator", err)
	ok(t, "remove an administrator", k.m.RemoveMember(admin, api.RoleAdministrator, adaID))

	// admin still holds the administrator's policies it was signed in with.
	trail, err := k.m.Audit(admin, 0)
	ok(t, "audit", err)
	var adds, removes int
	for _, e := range trail {
		switch e.Action {
		case "group.member.add":
			adds++
		case "group.member.remove":
			removes++
		}
	}
	if adds != 3 || removes != 2 {
		t.Fatalf("audited %d adds and %d removes", adds, removes)
	}
}

// TestUnitMembersOnABrokenTable: each group-membership call reports a
// table it can't read or write rather than answering with a partial list
// or a change half made.
func TestUnitMembersOnABrokenTable(t *testing.T) {
	for _, table := range []string{
		"identity_roles", "identity_role_assignments", "identity_policy_versions",
		"identity_policy_attachments", "identity_last_accessed", "identity_audit",
	} {
		t.Run(table, func(t *testing.T) {
			url := "sqlite:" + filepath.Join(t.TempDir(), "identity.db")
			k := newKit(t, url)
			admin := k.setUp(t)
			k.invite(t, admin, "bob@example.com", api.RoleEditor)
			bob := k.user(t, admin, "bob@example.com").ID
			g, err := k.m.CreateRole(admin, api.RoleInput{Name: "Leads"})
			ok(t, "group", err)
			_, err = k.m.AddMembers(admin, g.ID, []string{bob})
			ok(t, "add", err)
			if _, err := sqldbOpen(t, url).Exec(t.Context(), "DROP TABLE "+table); err != nil {
				t.Fatal(err)
			}
			failed := 0
			for _, err := range []error{
				func() error { _, err := k.m.Roles(admin); return err }(),
				func() error { _, err := k.m.Members(admin, g.ID); return err }(),
				func() error { _, err := k.m.AddMembers(admin, api.RoleViewer, []string{bob}); return err }(),
				// Before RemoveMember, so the group still has someone in it.
				func() error {
					_, err := k.m.LastAccessed(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: g.ID})
					return err
				}(),
				k.m.RemoveMember(admin, g.ID, bob),
			} {
				if err != nil {
					failed++
				}
			}
			if failed == 0 {
				t.Fatalf("nothing noticed %s was gone", table)
			}
		})
	}
}
