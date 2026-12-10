package api_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/weaveplatform/spaceweave/api"
	"github.com/weaveplatform/spaceweave/internal/devtools/openapibundle"
	"github.com/weaveplatform/spaceweave/internal/devtools/optable"
)

func TestUnitCommittedContracts(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		document     []byte
	}{
		{"api", "/api/v1", api.Product}, {"operator", "/operator/v1", api.Operator},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundled, err := openapibundle.Bundle("src/" + tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(bundled, tc.document) {
				t.Fatal("contract bundle is stale; run make generate")
			}
			doc, err := openapi3.NewLoader().LoadFromData(tc.document)
			if err != nil {
				t.Fatal(err)
			}
			if err := doc.Validate(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(doc.Servers) != 1 || doc.Servers[0].URL != tc.prefix {
				t.Fatal("wrong surface prefix")
			}
			seen := map[string]bool{}
			for path, item := range doc.Paths.Map() {
				for method, operation := range item.Operations() {
					if operation.OperationID == "" || seen[operation.OperationID] {
						t.Fatalf("unstable/duplicate operation ID %s %s", method, path)
					}
					seen[operation.OperationID] = true
					if operation.Responses.Status(500) == nil ||
						operation.Responses.Status(400) == nil {
						t.Fatalf("missing problem responses: %s", path)
					}
					// The operator API reads diagnostics and administers the
					// installation (the brand, the places plans belong to,
					// and who may sign in); it never changes a floorplan
					// itself.
					if tc.name == "operator" && method != "GET" && !slices.ContainsFunc(operatorWrites, func(p string) bool {
						return path == p || strings.HasPrefix(path, p+"/")
					}) {
						t.Fatalf("operator writes are administration only: %s %s", method, path)
					}
				}
			}
			operatorOps := []string{
				"getAdminDashboard", "listAdminDashboardCardItems", "getMyAdminDashboardView", "updateMyAdminDashboardView", "resetMyAdminDashboardView",
				"getRuntime", "streamRuntimeResources", "getOperatorBranding", "saveBranding", "resetBranding", "putBrandingLogo", "removeBrandingLogo",
				"getOperatorPlaces", "updateOrganisation", "createSite", "updateSite", "deleteSite",
				"createBuilding", "updateBuilding", "deleteBuilding", "createFloor", "updateFloor", "deleteFloor",
				"assignFloorPlan", "unassignFloorPlan",
				"listUsers", "inviteUser", "getUser", "updateUser", "resetUserPassword",
				"listGroups", "createGroup", "updateGroup", "deleteGroup", "listGroupMembers", "addGroupMembers", "removeGroupMember",
				"getAccessSettings", "updateAccessSettings",
				"listApplicationTokens", "createApplicationToken", "revokeApplicationToken",
				"listEvents", "listEventTypes", "listEventSubscriptions", "createEventSubscription", "getEventSubscription",
				"updateEventSubscription", "deleteEventSubscription", "rotateEventSubscriptionSecret",
				"testEventSubscription", "listEventDeliveries", "redeliverEvent",
				"listIdentityProviders", "createIdentityProvider", "getIdentityProvider", "updateIdentityProvider",
				"deleteIdentityProvider", "checkIdentityProvider",
				"listPolicies", "createPolicy", "getPolicy", "deletePolicy", "listPolicyVersions", "createPolicyVersion",
				"getPolicyVersion", "deletePolicyVersion", "setDefaultPolicyVersion", "listEntitiesForPolicy", "validatePolicy",
				"getPrincipalPermissions", "attachPrincipalPolicy", "detachPrincipalPolicy", "putPrincipalPolicy",
				"deletePrincipalPolicy", "putPermissionsBoundary", "deletePermissionsBoundary", "getLastAccessed",
				"listGuardrails", "attachGuardrail", "detachGuardrail",
			}
			if tc.name == "operator" && len(seen) != len(operatorOps) {
				t.Fatalf("operator API has operations beyond diagnostics and administration: %v", seen)
			}
			for _, op := range operatorOps {
				if tc.name == "operator" && !seen[op] {
					t.Fatalf("operator API lacks %s", op)
				}
			}
		})
	}
}

// operatorWrites are the path prefixes operator writes may use.
var operatorWrites = []string{
	"/dashboard/view",
	"/branding", "/organisation", "/sites", "/buildings", "/floors",
	"/users", "/groups", "/access-settings", "/application-tokens", "/identity-providers",
	"/policies", "/policy-validation", "/principals", "/guardrails", "/event-subscriptions",
}

func TestUnitProductMutationHeaderIsPartOfContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromData(api.Product)
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if method != "POST" && method != "PUT" && method != "PATCH" && method != "DELETE" {
				continue
			}
			found := false
			for _, param := range op.Parameters {
				p := param.Value
				if p != nil && p.In == "header" && p.Name == "X-Spaceweave" {
					found = p.Required && p.Schema != nil && len(p.Schema.Value.Enum) == 1 &&
						p.Schema.Value.Enum[0] == "1"
				}
			}
			if !found {
				t.Fatalf("mutation guard missing from %s %s", method, path)
			}
		}
	}
}

// The product calls them groups; a "role" left in an operation or schema
// name would surface in every generated client and server.
func TestUnitContractsSayGroupsNotRoles(t *testing.T) {
	for name, document := range map[string][]byte{"api": api.Product, "operator": api.Operator} {
		doc, err := openapi3.NewLoader().LoadFromData(document)
		if err != nil {
			t.Fatal(err)
		}
		for path, item := range doc.Paths.Map() {
			for method, op := range item.Operations() {
				if strings.Contains(strings.ToLower(op.OperationID), "role") {
					t.Errorf("%s: %s %s is named %s", name, method, path, op.OperationID)
				}
			}
		}
		for schema := range doc.Components.Schemas {
			if strings.Contains(strings.ToLower(schema), "role") {
				t.Errorf("%s: schema %s", name, schema)
			}
		}
	}
}

// Every operation names a cost class the rate limits know, or none, and
// declares the 429 those limits answer with.
func TestUnitContractsDeclareCostAndRateLimit(t *testing.T) {
	for name, document := range map[string][]byte{"api": api.Product, "operator": api.Operator} {
		doc, err := openapi3.NewLoader().LoadFromData(document)
		if err != nil {
			t.Fatal(err)
		}
		for path, item := range doc.Paths.Map() {
			for method, op := range item.Operations() {
				if v, ok := op.Extensions[optable.CostExtension]; ok && !slices.ContainsFunc(optable.Costs, func(c string) bool { return c == v }) {
					t.Errorf("%s: %s %s has cost %v", name, method, path, v)
				}
				if v, ok := op.Extensions[optable.IdempotentExtension]; ok && v != true && v != false {
					t.Errorf("%s: %s %s has idempotent %v", name, method, path, v)
				}
				if r := op.Responses.Status(429); r == nil || r.Ref != "#/components/responses/RateLimited" {
					t.Errorf("%s: %s %s does not declare the rate limit's 429", name, method, path)
				}
			}
		}
		if _, err := optable.Read(optable.Contract{API: name, Document: document}); err != nil {
			t.Error(err)
		}
	}
}
