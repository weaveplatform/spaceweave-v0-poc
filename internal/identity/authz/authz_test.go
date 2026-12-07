package authz_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

const (
	london   = "srn:spaceweave:places::site/lon"
	l3       = "srn:spaceweave:places::site/lon/building/b1/floor/l3"
	l3Plan   = kernel.SRN("srn:spaceweave:floorplans::site/lon/building/b1/floor/l3/plan/p1")
	gPlan    = kernel.SRN("srn:spaceweave:floorplans::site/lon/building/b1/floor/g/plan/p2")
	manPlan  = kernel.SRN("srn:spaceweave:floorplans::site/man/building/m1/floor/g/plan/p3")
	loosePln = kernel.SRN("srn:spaceweave:floorplans::plan/p4")
)

var now = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func doc(t *testing.T, text string) kernel.Document {
	t.Helper()
	d, fs := policy.Validate(text, kernel.KindIdentity)
	if policy.Errors(fs) {
		t.Fatalf("invalid test policy: %+v", fs)
	}
	return d
}

func pol(t *testing.T, name string, kind kernel.PolicyKind, text string) kernel.Policy {
	t.Helper()
	return kernel.Policy{SRN: kernel.SRN("srn:spaceweave:identity::policy/" + name), Name: name, Version: "v1", Kind: kind, Document: doc(t, text)}
}

func guardrail(t *testing.T, name string, target kernel.SRN, text string) kernel.Policy {
	t.Helper()
	p := pol(t, name, kernel.KindGuardrail, text)
	p.Target = target
	return p
}

const (
	editL3 = `{"Version":"2026-12-01","Statement":[{"Sid":"EditL3","Effect":"Allow",
		"Action":["floorplans:Get*","floorplans:UpdateFloorPlan","floorplans:DeleteFloorPlan"],
		"Resource":"srn:spaceweave:*::site/lon/building/b1/floor/l3/*"}]}`
	denyDelete = `{"Version":"2026-12-01","Statement":[{"Sid":"NoDelete","Effect":"Deny",
		"Action":"floorplans:DeleteFloorPlan","Resource":"*"}]}`
	readOnly = `{"Version":"2026-12-01","Statement":[{"Sid":"Read","Effect":"Allow",
		"Action":["*:Get*","*:List*"],"Resource":"*"}]}`
	allowAll = `{"Version":"2026-12-01","Statement":[{"Sid":"All","Effect":"Allow","Action":"*","Resource":"*"}]}`
)

func ask(t *testing.T, p kernel.Principal, g []kernel.Policy, a kernel.Action, r kernel.SRN) kernel.Decision {
	t.Helper()
	d, err := authz.Decide(authz.Request{Principal: p, Guardrails: g, Action: a, Resource: r, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func user(ps ...kernel.Policy) kernel.Principal {
	return kernel.Principal{ID: "raj", Kind: kernel.KindUser, Via: kernel.ViaSession, Policies: ps, Groups: []string{"editor"}}
}

func TestUnitDecideTruthTable(t *testing.T) {
	t.Parallel()
	edit := pol(t, "Edit", kernel.KindIdentity, editL3)
	deny := pol(t, "Deny", kernel.KindIdentity, denyDelete)
	boundary := pol(t, "Bound", kernel.KindBoundary, readOnly)
	scpDeny := guardrail(t, "NoDelete", kernel.OrganisationSRN, denyDelete)
	scpAll := guardrail(t, "Full", kernel.OrganisationSRN, allowAll)
	scpReadLondon := guardrail(t, "ReadLondon", london, readOnly)
	cases := []struct {
		name    string
		p       kernel.Principal
		g       []kernel.Policy
		a       kernel.Action
		r       kernel.SRN
		outcome kernel.Outcome
		sid     string
	}{
		{"no policy denies implicitly", user(), nil, kernel.GetFloorPlan, l3Plan, kernel.ImplicitDeny, ""},
		{"allow in subtree", user(edit), nil, kernel.UpdateFloorPlan, l3Plan, kernel.Allowed, "EditL3"},
		{"allow stops at subtree", user(edit), nil, kernel.UpdateFloorPlan, gPlan, kernel.ImplicitDeny, ""},
		{"action not allowed", user(edit), nil, kernel.ApproveFloorPlan, l3Plan, kernel.ImplicitDeny, ""},
		{"explicit deny wins", user(edit, deny), nil, kernel.DeleteFloorPlan, l3Plan, kernel.ExplicitDeny, "NoDelete"},
		{"boundary narrows", user(edit, boundary), nil, kernel.UpdateFloorPlan, l3Plan, kernel.ImplicitDeny, "NotAllowed"},
		{"boundary passes reads", user(edit, boundary), nil, kernel.GetFloorPlan, l3Plan, kernel.Allowed, "EditL3"},
		{"boundary alone grants nothing", user(boundary), nil, kernel.GetFloorPlan, l3Plan, kernel.ImplicitDeny, ""},
		{"guardrail deny", user(edit), []kernel.Policy{scpAll, scpDeny}, kernel.DeleteFloorPlan, l3Plan, kernel.ExplicitDeny, "NoDelete"},
		{"guardrail allows rest", user(edit), []kernel.Policy{scpAll, scpDeny}, kernel.UpdateFloorPlan, l3Plan, kernel.Allowed, "EditL3"},
		{"site guardrail ceiling", user(edit), []kernel.Policy{scpReadLondon}, kernel.UpdateFloorPlan, l3Plan, kernel.ImplicitDeny, "NotAllowed"},
		{
			"site guardrail outside its site", user(pol(t, "All", kernel.KindIdentity, allowAll)),
			[]kernel.Policy{scpReadLondon},
			kernel.UpdateFloorPlan, manPlan, kernel.Allowed, "All",
		},
		{
			"site guardrail on a loose plan", user(pol(t, "All", kernel.KindIdentity, allowAll)),
			[]kernel.Policy{scpReadLondon},
			kernel.UpdateFloorPlan, loosePln, kernel.Allowed, "All",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := ask(t, c.p, c.g, c.a, c.r)
			if d.Outcome != c.outcome {
				t.Fatalf("outcome = %s, want %s (%+v)", d.Outcome, c.outcome, d.Reasons)
			}
			if c.sid != "" && !strings.Contains(sids(d), c.sid) {
				t.Errorf("reasons %s lack %s", sids(d), c.sid)
			}
		})
	}
}

func sids(d kernel.Decision) string {
	var out []string
	for _, r := range d.Reasons {
		out = append(out, r.Sid)
	}
	return strings.Join(out, ",")
}

func TestUnitDecideConditions(t *testing.T) {
	t.Parallel()
	until := pol(t, "Review", kernel.KindIdentity, `{"Version":"2026-12-01","Statement":[{"Sid":"Until","Effect":"Allow",
		"Action":"floorplans:ApproveFloorPlan","Resource":"*","Condition":{"DateLessThan":{"sw:CurrentTime":"2026-12-07T12:00:00Z"},
		"DateGreaterThan":{"sw:CurrentTime":"2026-12-01"},"StringEquals":{"sw:AuthMethod":["session","token"]},
		"StringLike":{"sw:PrincipalSrn":"srn:spaceweave:identity::user/*"},"Bool":{"sw:SecureTransport":"false"},
		"StringNotEquals":{"sw:PrincipalType":"application"},"StringNotLike":{"sw:PrincipalType":"anon*"}}}]}`)
	if d := ask(t, user(until), nil, kernel.ApproveFloorPlan, l3Plan); !d.Allowed() {
		t.Fatalf("before expiry: %+v", d)
	}
	d, err := authz.Decide(authz.Request{Principal: user(until), Action: kernel.ApproveFloorPlan, Resource: l3Plan, Now: now.Add(3 * time.Hour)})
	if err != nil || d.Allowed() {
		t.Fatalf("after expiry: %+v %v", d, err)
	}
	groups := guardrail(t, "OnlyAdmins", kernel.OrganisationSRN, `{"Version":"2026-12-01","Statement":[
		{"Sid":"All","Effect":"Allow","Action":"*","Resource":"*"},
		{"Sid":"DenyDelete","Effect":"Deny","Action":"floorplans:DeleteFloorPlan","Resource":"*",
		 "Condition":{"ForAllValues:StringNotEquals":{"sw:PrincipalGroups":["administrator"]}}}]}`)
	all := pol(t, "All", kernel.KindIdentity, allowAll)
	admin := user(all)
	admin.Groups = []string{"administrator"}
	if d := ask(t, admin, []kernel.Policy{groups}, kernel.DeleteFloorPlan, l3Plan); !d.Allowed() {
		t.Errorf("admin exempt: %+v", d)
	}
	if d := ask(t, user(all), []kernel.Policy{groups}, kernel.DeleteFloorPlan, l3Plan); d.Outcome != kernel.ExplicitDeny {
		t.Errorf("non-admin: %+v", d)
	}
	sets := pol(t, "Sets", kernel.KindIdentity, `{"Version":"2026-12-01","Statement":[{"Effect":"Allow","Action":"floorplans:GetFloorPlan",
		"Resource":"*","Condition":{"ForAnyValue:StringEquals":{"sw:PrincipalGroups":["editor"]},
		"ForAllValues:StringEquals":{"sw:PrincipalGroups":["editor","viewer"]}}}]}`)
	if d := ask(t, user(sets), nil, kernel.GetFloorPlan, l3Plan); !d.Allowed() || d.Reasons[0].Sid != "Statement1" {
		t.Errorf("set conditions: %+v", d)
	}
}

func TestUnitDecideNotActionAndVariable(t *testing.T) {
	t.Parallel()
	p := pol(t, "Mine", kernel.KindIdentity, `{"Version":"2026-12-01","Statement":[
		{"Sid":"Own","Effect":"Allow","Action":"identity:*PersonalToken*","Resource":"srn:spaceweave:identity::user/${sw:PrincipalId}"},
		{"Sid":"NotIdentity","Effect":"Allow","NotAction":"identity:*","Resource":"*"}]}`)
	if !ask(t, user(p), nil, kernel.CreatePersonalToken, kernel.IdentitySRN(kernel.ResUser, "raj")).Allowed() {
		t.Error("own tokens refused")
	}
	if ask(t, user(p), nil, kernel.CreatePersonalToken, kernel.IdentitySRN(kernel.ResUser, "sam")).Allowed() {
		t.Error("someone else's tokens allowed")
	}
	if !ask(t, user(p), nil, kernel.UpdateBranding, kernel.BrandSRN).Allowed() || ask(t, user(p), nil, kernel.ListUsers, "*").Allowed() {
		t.Error("NotAction")
	}
}

func TestUnitDecideErrors(t *testing.T) {
	t.Parallel()
	bad := kernel.Policy{Name: "Bad", Kind: kernel.KindIdentity, Document: kernel.Document{Statement: []kernel.Statement{{
		Effect: kernel.Allow, Action: kernel.StringList{"*"}, Resource: kernel.StringList{"*"},
		Condition: map[string]kernel.Conditions{"NumericEquals": {"sw:CurrentTime": {"1"}}},
	}}}}
	if _, err := authz.Decide(authz.Request{Principal: user(bad), Action: kernel.GetFloorPlan, Resource: l3Plan, Now: now}); !errors.Is(err, authz.ErrEvaluation) {
		t.Errorf("err = %v", err)
	}
	for _, c := range []map[string]kernel.Conditions{
		{"StringEquals": {"sw:Nope": {"x"}}},
		{"StringEquals": {"sw:AuthMethod": {}}},
		{"DateLessThan": {"sw:CurrentTime": {"soon"}}},
		{"Bool": {"sw:SecureTransport": {"maybe"}}},
		{"ForAnyValue:StringLike": {"sw:PrincipalGroups": {"a"}}},
		{"NumericLessThan": {"sw:CurrentTime": {"1"}}},
		{"ForAnyValue:Nope": {"sw:PrincipalGroups": {"a"}}},
	} {
		bad.Document.Statement[0].Condition = c
		if _, err := authz.Compile(user(bad), nil, kernel.GetFloorPlan); err == nil {
			t.Errorf("%v compiled", c)
		}
		g := bad
		g.Kind, g.Target = kernel.KindGuardrail, kernel.OrganisationSRN
		if _, err := authz.Compile(user(), []kernel.Policy{g}, kernel.GetFloorPlan); err == nil {
			t.Errorf("guardrail %v compiled", c)
		}
	}
}

func TestUnitCompileText(t *testing.T) {
	t.Parallel()
	c, err := authz.Compile(user(pol(t, "Edit", kernel.KindIdentity, editL3), pol(t, "B", kernel.KindBoundary, editL3)),
		[]kernel.Policy{guardrail(t, "R", london, readOnly), guardrail(t, "R2", london, denyDelete)}, kernel.UpdateFloorPlan)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(c.Text, "\n")
	for _, want := range []string{"permit", "forbid", "unless", "like", `@sid("EditL3")`} {
		if !strings.Contains(text, want) {
			t.Errorf("compiled text lacks %q:\n%s", want, text)
		}
	}
}

func TestUnitSchemaIsCurrent(t *testing.T) {
	t.Parallel()
	const file = "../../../docs/access/spaceweave.cedarschema"
	got := authz.Schema()
	if os.Getenv("UPDATE_CEDAR_SCHEMA") == "1" {
		if err := os.WriteFile(file, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil || string(want) != got {
		t.Errorf("docs/access/spaceweave.cedarschema is stale; run UPDATE_CEDAR_SCHEMA=1 go test ./internal/identity/authz (%v)", err)
	}
}
