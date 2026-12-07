package app

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	server "github.com/weaveplatform/spaceweave/internal/floorplans/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/gateway/operations"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

// TestUnitPolicyAdministration drives every policy route as the IAM
// console does: policies and their versions, attachments, inline
// policies, boundaries, guardrails and the access advisor.
func TestUnitPolicyAdministration(t *testing.T) {
	r, demo := demoRig(t)
	sam := r.signIn(demo.Accounts[0])
	get := func(path string, into any) { r.expect(exchange{method: "GET", path: path, cookie: sam}, 200, into) }
	send := func(method, path, body string, status int, into any) {
		r.expect(exchange{method: method, path: path, cookie: sam, browser: true, body: body}, status, into)
	}
	doc := func(action string) string {
		return fmt.Sprintf(`{\"Version\":\"2026-12-01\",\"Statement\":[{\"Sid\":\"S\",\"Effect\":\"Allow\",\"Action\":\"%s\",\"Resource\":\"*\"}]}`, action)
	}

	var p struct{ ID, SRN, DefaultVersion string }
	send("POST", "/operator/v1/policies", `{"name":"Reviewers","description":"r","document":"`+doc("floorplans:ApproveFloorPlan")+`"}`, 201, &p)
	if p.SRN != "srn:spaceweave:identity::policy/Reviewers" {
		t.Fatalf("policy %+v", p)
	}
	send("POST", "/operator/v1/policies", `{"name":"Bad","document":"`+doc("floorplans:Nope")+`"}`, 422, nil)
	get("/operator/v1/policies/Reviewers", &p)
	var v struct{ Version string }
	send("POST", "/operator/v1/policies/Reviewers/versions", `{"document":"`+doc("floorplans:RejectFloorPlan")+`","setAsDefault":true}`, 201, &v)
	var vs struct{ Versions []struct{ Version string } }
	get("/operator/v1/policies/Reviewers/versions", &vs)
	get("/operator/v1/policies/Reviewers/versions/v1", &v)
	send("PUT", "/operator/v1/policies/Reviewers/default-version", `{"version":"v1"}`, 200, &p)
	send("DELETE", "/operator/v1/policies/Reviewers/versions/v2", "", 204, nil)
	if len(vs.Versions) != 2 || p.DefaultVersion != "v1" {
		t.Fatalf("versions %+v %+v", vs, p)
	}
	var found struct{ Findings []struct{ Code string } }
	send("POST", "/operator/v1/policy-validation", `{"document":"`+doc("*")+`","kind":"identity"}`, 200, &found)
	if len(found.Findings) != 1 || found.Findings[0].Code != "FULL_ACCESS" {
		t.Fatalf("findings %+v", found)
	}

	var users struct{ Users []struct{ ID, Name string } }
	get("/operator/v1/users", &users)
	raj := ""
	for _, u := range users.Users {
		if strings.HasPrefix(u.Name, "Raj") {
			raj = "/operator/v1/principals/user/" + u.ID
		}
	}
	send("PUT", raj+"/attached-policies/Reviewers", "", 204, nil)
	send("PUT", raj+"/inline-policies/Extra", `{"document":"`+doc("floorplans:GetFloorPlan")+`"}`, 200, nil)
	send("PUT", raj+"/permissions-boundary", `{"policyId":"ReadOnlyAccess"}`, 204, nil)
	var perms struct {
		Attached []struct{ Name string }
		Inline   []struct{ Name string }
		Boundary *struct{ Name string }
	}
	get(raj+"/permissions", &perms)
	if len(perms.Attached) != 1 || len(perms.Inline) != 2 || perms.Boundary == nil {
		t.Fatalf("permissions %+v", perms)
	}
	var entities struct{ Entities []struct{ Name string } }
	get("/operator/v1/policies/Reviewers/entities", &entities)
	if len(entities.Entities) != 1 {
		t.Fatalf("entities %+v", entities)
	}
	send("DELETE", "/operator/v1/policies/Reviewers", "", 409, nil)
	send("DELETE", raj+"/permissions-boundary", "", 204, nil)
	send("DELETE", raj+"/inline-policies/Extra", "", 204, nil)
	send("DELETE", raj+"/attached-policies/Reviewers", "", 204, nil)
	send("DELETE", "/operator/v1/policies/Reviewers", "", 204, nil)
	var accessed struct{ Accessed []struct{ Action string } }
	get(raj+"/last-accessed", &accessed)

	var policies struct{ Policies []struct{ Name string } }
	get("/operator/v1/policies?type=spaceweave-managed&kind=guardrail", &policies)
	if len(policies.Policies) != 1 {
		t.Fatalf("managed guardrails %+v", policies)
	}
	var gs struct {
		Guardrails []struct{ PolicyID, Target string }
	}
	get("/operator/v1/guardrails", &gs)
	if len(gs.Guardrails) != 1 || gs.Guardrails[0].PolicyID != "DenyPlanDeletion" {
		t.Fatalf("guardrails %+v", gs)
	}
	send("POST", "/operator/v1/guardrails", `{"policyId":"FullAccessGuardrail","target":"srn:spaceweave:places::organisation"}`, 201, nil)
	send("DELETE", "/operator/v1/guardrails/FullAccessGuardrail?target="+url.QueryEscape("srn:spaceweave:places::organisation"), "", 204, nil)

	var plan struct{ SRN string }
	r.expect(exchange{method: "GET", path: "/api/v1/floorplans/london-l3-1/permissions", cookie: sam}, 404, &plan)
}

func TestUnitPoliciesNotServed(t *testing.T) {
	dir, generated := site(t)
	product := &server.Server{}
	operator := &operations.Server{}
	auth := people{tokens: map[string]idapi.Principal{"admin": who(idapi.Capabilities...)}}
	r := &rig{t: t, router: Router(dir, generated, nil, product.Handler(), Surfaces{
		Product: product.ProductHandler(), Operator: operator.Handler(), Identity: auth,
	})}
	r.expect(exchange{method: "GET", path: "/operator/v1/policies", token: "admin"}, 404, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/floorplans/x/permissions", token: "admin"}, 404, nil)
	r.expect(exchange{
		method: "POST", path: "/api/v1/policy-simulator", token: "admin", browser: true,
		body: `{"principal":{"type":"user","id":"u"},"actions":["*"]}`,
	}, 404, nil)
}
