package server

import (
	"context"
	"net/http"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

// ListActions is the action catalogue: every action and its access level
// and resource types, the SRN formats, and the condition keys and
// operators a policy may use.
func (p productServer) ListActions(context.Context, transport.ListActionsRequestObject) (transport.ListActionsResponseObject, error) {
	return productJSON(http.StatusOK, map[string]any{
		"services": kernel.Services(), "actions": kernel.Catalogue, "resourceTypes": kernel.ResourceTypes,
		"conditionKeys": idapi.ConditionKeys, "conditionOperators": idapi.ConditionOperators, "policyVersion": kernel.PolicyVersion,
	}), nil
}

// SimulatePolicy decides requests as a principal would make them.
func (p productServer) SimulatePolicy(ctx context.Context, req transport.SimulatePolicyRequestObject) (transport.SimulatePolicyResponseObject, error) {
	if p.server.Access == nil {
		return productProblem(http.StatusNotFound, "Policies are not managed here."), nil
	}
	b := req.Body
	in := idapi.SimulationInput{
		Principal: idapi.PrincipalRef{Type: idapi.PrincipalType(b.Principal.Type), ID: b.Principal.Id}, Actions: b.Actions,
	}
	if b.Resources != nil {
		in.Resources = *b.Resources
	}
	if b.CurrentTime != nil {
		in.CurrentTime = *b.CurrentTime
	}
	if b.AuthMethod != nil {
		in.AuthMethod = string(*b.AuthMethod)
	}
	out, err := p.server.Access.Simulate(ctx, in)
	if err != nil {
		return p.identityFailure(err), nil
	}
	return productJSON(http.StatusOK, out), nil
}

// planActions are the actions a floor plan's page may offer.
var planActions = []kernel.Action{
	kernel.GetFloorPlan, kernel.UpdateFloorPlan, kernel.RetraceFloorPlan, kernel.DeleteFloorPlan,
	kernel.ApproveFloorPlan, kernel.RejectFloorPlan,
}

// GetFloorplanPermissions is what the caller may do to one plan, decided
// as each request would be, so the page shows only buttons that work.
func (p productServer) GetFloorplanPermissions(
	ctx context.Context, req transport.GetFloorplanPermissionsRequestObject,
) (transport.GetFloorplanPermissionsResponseObject, error) {
	if p.server.Access == nil {
		return productProblem(http.StatusNotFound, "Policies are not managed here."), nil
	}
	if _, err := p.server.Store.Get(req.Id); err != nil {
		return p.failure(err), nil
	}
	tree, err := p.placeTree(ctx)
	if err != nil {
		return p.failure(err), nil
	}
	srn := tree.PlanSRN(req.Id)
	actions, err := p.server.Access.Allowed(ctx, srn, planActions)
	if err != nil {
		return p.identityFailure(err), nil
	}
	return productJSON(http.StatusOK, map[string]any{"srn": srn, "actions": actions}), nil
}
