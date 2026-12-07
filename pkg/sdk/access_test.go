package sdk

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// recorder answers every request with a generic success, a 204 for a
// delete or a 204-only write, and a 404 Problem for any path naming
// "fail", recording each request as "<method> <uri> <body>".
func recorder(got *[]string, noContent func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*got = append(*got, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		switch {
		case strings.Contains(r.URL.Path, "/fail"):
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"urn:spaceweave:problem:not-found","title":"Not found","status":404}`)
		case r.Method == http.MethodDelete || noContent(r):
			w.WriteHeader(http.StatusNoContent)
		default:
			jsonReply(w, map[string]any{"id": "x"})
		}
	})
}

type step struct {
	call func() error
	want string
}

func runSteps(t *testing.T, got *[]string, steps []step) {
	t.Helper()
	for _, s := range steps {
		*got = nil
		if err := s.call(); err != nil {
			t.Fatalf("%s: %v", s.want, err)
		}
		if len(*got) != 1 || (*got)[0] != s.want {
			t.Errorf("sent %q, want %q", *got, s.want)
		}
	}
}

func TestUnitAccess(t *testing.T) {
	var got []string
	c := clientFor(t, recorder(&got, func(r *http.Request) bool {
		return r.Method == http.MethodPut &&
			(strings.Contains(r.URL.Path, "/attached-policies/") || strings.HasSuffix(r.URL.Path, "/permissions-boundary"))
	}), WithToken("op"))
	ctx := t.Context()
	kind := operator.ListPoliciesParamsKind("guardrail")
	yes := true
	const principal = "/operator/v1/principals/user/usr_1"
	steps := []step{
		{func() error { _, err := c.Policies(ctx, &operator.ListPoliciesParams{Kind: &kind}); return err }, "GET /operator/v1/policies?kind=guardrail"},
		{func() error {
			_, err := c.CreatePolicy(ctx, operator.PolicyInput{Name: "P", Document: "{}"})
			return err
		}, `POST /operator/v1/policies {"document":"{}","name":"P"}`},
		{func() error { _, err := c.Policy(ctx, "pol_1"); return err }, "GET /operator/v1/policies/pol_1"},
		{func() error { return c.DeletePolicy(ctx, "pol_1") }, "DELETE /operator/v1/policies/pol_1"},
		{func() error {
			_, err := c.ValidatePolicy(ctx, operator.ValidationInput{Document: "{}"})
			return err
		}, `POST /operator/v1/policy-validation {"document":"{}"}`},
		{func() error { _, err := c.PolicyVersions(ctx, "pol_1"); return err }, "GET /operator/v1/policies/pol_1/versions"},
		{func() error {
			_, err := c.CreatePolicyVersion(ctx, "pol_1", operator.PolicyVersionInput{Document: "{}", SetAsDefault: &yes})
			return err
		}, `POST /operator/v1/policies/pol_1/versions {"document":"{}","setAsDefault":true}`},
		{func() error { _, err := c.PolicyVersion(ctx, "pol_1", "v2"); return err }, "GET /operator/v1/policies/pol_1/versions/v2"},
		{func() error { return c.DeletePolicyVersion(ctx, "pol_1", "v2") }, "DELETE /operator/v1/policies/pol_1/versions/v2"},
		{func() error { _, err := c.SetDefaultPolicyVersion(ctx, "pol_1", "v2"); return err },
			`PUT /operator/v1/policies/pol_1/default-version {"version":"v2"}`},
		{func() error { _, err := c.PolicyEntities(ctx, "pol_1"); return err }, "GET /operator/v1/policies/pol_1/entities"},
		{func() error { return c.AttachPolicy(ctx, PrincipalUser, "usr_1", "pol_1") }, "PUT " + principal + "/attached-policies/pol_1"},
		{func() error { return c.DetachPolicy(ctx, PrincipalGroup, "grp_1", "pol_1") },
			"DELETE /operator/v1/principals/group/grp_1/attached-policies/pol_1"},
		{func() error { _, err := c.PutInlinePolicy(ctx, PrincipalUser, "usr_1", "extra", "{}"); return err },
			"PUT " + principal + `/inline-policies/extra {"document":"{}"}`},
		{func() error { return c.DeleteInlinePolicy(ctx, PrincipalUser, "usr_1", "extra") }, "DELETE " + principal + "/inline-policies/extra"},
		{func() error { return c.SetPermissionsBoundary(ctx, PrincipalToken, "tok_1", "pol_1") },
			`PUT /operator/v1/principals/token/tok_1/permissions-boundary {"policyId":"pol_1"}`},
		{func() error { return c.RemovePermissionsBoundary(ctx, PrincipalUser, "usr_1") }, "DELETE " + principal + "/permissions-boundary"},
		{func() error { _, err := c.Permissions(ctx, PrincipalUser, "usr_1"); return err }, "GET " + principal + "/permissions"},
		{func() error { _, err := c.LastAccessed(ctx, PrincipalUser, "usr_1"); return err }, "GET " + principal + "/last-accessed"},
		{func() error { _, err := c.Guardrails(ctx); return err }, "GET /operator/v1/guardrails"},
		{func() error { _, err := c.AttachGuardrail(ctx, "pol_1", "srn:spaceweave:places::site/hq"); return err },
			`POST /operator/v1/guardrails {"policyId":"pol_1","target":"srn:spaceweave:places::site/hq"}`},
		{func() error { return c.DetachGuardrail(ctx, "pol_1", "srn:x") }, "DELETE /operator/v1/guardrails/pol_1?target=srn%3Ax"},
		{func() error { _, err := c.AccessSettings(ctx); return err }, "GET /operator/v1/access-settings"},
		{func() error {
			_, err := c.UpdateAccessSettings(ctx, 3, operator.AccessSettingsInput{SessionIdleMinutes: 30, SessionMaxHours: 8})
			return err
		}, `PUT /operator/v1/access-settings?basedOn=3 {"anonymousViewing":false,"sessionIdleMinutes":30,"sessionMaxHours":8}`},
		{func() error {
			_, err := c.SimulatePolicy(ctx, api.SimulationInput{
				Actions: []string{"floorplans:GetFloorPlan"}, Principal: api.PrincipalRef{Id: "usr_1", Type: "user"},
			})
			return err
		}, `POST /api/v1/policy-simulator {"actions":["floorplans:GetFloorPlan"],"principal":{"id":"usr_1","type":"user"}}`},
		{func() error { _, err := c.Actions(ctx); return err }, "GET /api/v1/actions"},
		{func() error { _, err := c.GetFloorplanPermissions(ctx, "plan-one"); return err }, "GET /api/v1/floorplans/plan-one/permissions"},
	}
	runSteps(t, &got, steps)

	got = nil
	for _, err := range []error{
		c.AttachPolicy(ctx, "role", "x", "p"),
		c.DetachPolicy(ctx, "role", "x", "p"),
		func() error { _, err := c.PutInlinePolicy(ctx, "role", "x", "n", "{}"); return err }(),
		c.DeleteInlinePolicy(ctx, "role", "x", "n"),
		c.SetPermissionsBoundary(ctx, "role", "x", "p"),
		c.RemovePermissionsBoundary(ctx, "role", "x"),
		func() error { _, err := c.Permissions(ctx, "role", "x"); return err }(),
		func() error { _, err := c.LastAccessed(ctx, "role", "x"); return err }(),
	} {
		if !errors.Is(err, ErrInput) {
			t.Errorf("want ErrInput, got %v", err)
		}
	}
	if len(got) != 0 {
		t.Errorf("an unknown principal kind was sent: %q", got)
	}
	var problem *Problem
	if err := c.DeletePolicy(ctx, "fail"); !errors.As(err, &problem) || problem.Status != http.StatusNotFound {
		t.Fatalf("%v", err)
	}
}
