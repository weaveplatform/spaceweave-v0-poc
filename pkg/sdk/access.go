package sdk

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// PrincipalKind names who a policy applies to: a person, a group or an
// application token.
type PrincipalKind string

// The kinds of principal.
const (
	PrincipalUser  PrincipalKind = "user"
	PrincipalGroup PrincipalKind = "group"
	PrincipalToken PrincipalKind = "token"
)

// checkPrincipal refuses an unknown kind here; sent, it would be a 404 that
// reads as if the principal did not exist.
func checkPrincipal(kind PrincipalKind) error {
	switch kind {
	case PrincipalUser, PrincipalGroup, PrincipalToken:
		return nil
	}
	return fmt.Errorf("%w: principal kind %q", ErrInput, kind)
}

// Policies is the managed policies: those Spaceweave manages and the
// customer-managed ones.
func (c *Client) Policies(ctx context.Context, params *operator.ListPoliciesParams) (*operator.PolicyList, error) {
	return decoded[operator.PolicyList](c.Operator.ListPolicies(ctx, params))
}

// CreatePolicy makes a customer-managed policy at version v1. A document
// with validation errors is refused with 422.
func (c *Client) CreatePolicy(ctx context.Context, in operator.PolicyInput) (*operator.ManagedPolicy, error) {
	return decoded[operator.ManagedPolicy](c.Operator.CreatePolicy(ctx, in))
}

// Policy is one managed policy and its default version.
func (c *Client) Policy(ctx context.Context, policyID string) (*operator.ManagedPolicy, error) {
	return decoded[operator.ManagedPolicy](c.Operator.GetPolicy(ctx, policyID))
}

// DeletePolicy deletes a customer-managed policy; one still attached to
// anything is refused with 409.
func (c *Client) DeletePolicy(ctx context.Context, policyID string) error {
	return closed(checked(c.Operator.DeletePolicy(ctx, policyID)))
}

// ValidatePolicy checks a policy document without saving it: errors such
// as unknown actions, and security warnings such as broad wildcards.
func (c *Client) ValidatePolicy(ctx context.Context, in operator.ValidationInput) (*operator.ValidationResult, error) {
	return decoded[operator.ValidationResult](c.Operator.ValidatePolicy(ctx, in))
}

// PolicyVersions is a policy's versions, newest first.
func (c *Client) PolicyVersions(ctx context.Context, policyID string) (*operator.PolicyVersionList, error) {
	return decoded[operator.PolicyVersionList](c.Operator.ListPolicyVersions(ctx, policyID))
}

// CreatePolicyVersion adds a version, the default if asked. A policy keeps
// at most five; a sixth is refused with 409.
func (c *Client) CreatePolicyVersion(
	ctx context.Context, policyID string, in operator.PolicyVersionInput,
) (*operator.PolicyVersion, error) {
	return decoded[operator.PolicyVersion](c.Operator.CreatePolicyVersion(ctx, policyID, in))
}

// PolicyVersion is one version of a policy.
func (c *Client) PolicyVersion(ctx context.Context, policyID, versionID string) (*operator.PolicyVersion, error) {
	return decoded[operator.PolicyVersion](c.Operator.GetPolicyVersion(ctx, policyID, versionID))
}

// DeletePolicyVersion deletes a version; the default one is refused with 409.
func (c *Client) DeletePolicyVersion(ctx context.Context, policyID, versionID string) error {
	return closed(checked(c.Operator.DeletePolicyVersion(ctx, policyID, versionID)))
}

// SetDefaultPolicyVersion puts a version in force, which is also how a
// change is rolled back.
func (c *Client) SetDefaultPolicyVersion(ctx context.Context, policyID, version string) (*operator.ManagedPolicy, error) {
	return decoded[operator.ManagedPolicy](c.Operator.SetDefaultPolicyVersion(ctx, policyID,
		operator.DefaultVersionInput{Version: version}))
}

// PolicyEntities is the people, groups and tokens a policy is attached to,
// and the places it guards.
func (c *Client) PolicyEntities(ctx context.Context, policyID string) (*operator.PolicyEntityList, error) {
	return decoded[operator.PolicyEntityList](c.Operator.ListEntitiesForPolicy(ctx, policyID))
}

// AttachPolicy attaches a managed policy to a person, group or token.
func (c *Client) AttachPolicy(ctx context.Context, kind PrincipalKind, principalID, policyID string) error {
	if err := checkPrincipal(kind); err != nil {
		return err
	}
	return closed(checked(c.Operator.AttachPrincipalPolicy(ctx,
		operator.AttachPrincipalPolicyParamsPrincipalType(kind), principalID, policyID)))
}

// DetachPolicy detaches a managed policy; a built-in group's own policies
// are refused with 409.
func (c *Client) DetachPolicy(ctx context.Context, kind PrincipalKind, principalID, policyID string) error {
	if err := checkPrincipal(kind); err != nil {
		return err
	}
	return closed(checked(c.Operator.DetachPrincipalPolicy(ctx,
		operator.DetachPrincipalPolicyParamsPrincipalType(kind), principalID, policyID)))
}

// PutInlinePolicy adds or replaces a principal's inline policy by name.
func (c *Client) PutInlinePolicy(
	ctx context.Context, kind PrincipalKind, principalID, name, document string,
) (*operator.InlinePolicy, error) {
	if err := checkPrincipal(kind); err != nil {
		return nil, err
	}
	return decoded[operator.InlinePolicy](c.Operator.PutPrincipalPolicy(ctx,
		operator.PutPrincipalPolicyParamsPrincipalType(kind), principalID, name,
		operator.InlinePolicyInput{Document: document}))
}

// DeleteInlinePolicy deletes a principal's inline policy.
func (c *Client) DeleteInlinePolicy(ctx context.Context, kind PrincipalKind, principalID, name string) error {
	if err := checkPrincipal(kind); err != nil {
		return err
	}
	return closed(checked(c.Operator.DeletePrincipalPolicy(ctx,
		operator.DeletePrincipalPolicyParamsPrincipalType(kind), principalID, name)))
}

// SetPermissionsBoundary sets the most a person's or token's identity
// policies can grant. Groups have none (422).
func (c *Client) SetPermissionsBoundary(ctx context.Context, kind PrincipalKind, principalID, policyID string) error {
	if err := checkPrincipal(kind); err != nil {
		return err
	}
	return closed(checked(c.Operator.PutPermissionsBoundary(ctx,
		operator.PutPermissionsBoundaryParamsPrincipalType(kind), principalID,
		operator.BoundaryInput{PolicyId: policyID})))
}

// RemovePermissionsBoundary removes a principal's permissions boundary.
func (c *Client) RemovePermissionsBoundary(ctx context.Context, kind PrincipalKind, principalID string) error {
	if err := checkPrincipal(kind); err != nil {
		return err
	}
	return closed(checked(c.Operator.DeletePermissionsBoundary(ctx,
		operator.DeletePermissionsBoundaryParamsPrincipalType(kind), principalID)))
}

// Permissions is a principal's attached managed policies (their own and
// their groups'), inline policies and permissions boundary.
func (c *Client) Permissions(ctx context.Context, kind PrincipalKind, principalID string) (*operator.Permissions, error) {
	if err := checkPrincipal(kind); err != nil {
		return nil, err
	}
	return decoded[operator.Permissions](c.Operator.GetPrincipalPermissions(ctx,
		operator.GetPrincipalPermissionsParamsPrincipalType(kind), principalID))
}

// LastAccessed is when a principal last had each action allowed; for a
// group, when any member last did.
func (c *Client) LastAccessed(ctx context.Context, kind PrincipalKind, principalID string) (*operator.LastAccessedList, error) {
	if err := checkPrincipal(kind); err != nil {
		return nil, err
	}
	return decoded[operator.LastAccessedList](c.Operator.GetLastAccessed(ctx,
		operator.GetLastAccessedParamsPrincipalType(kind), principalID))
}

// Guardrails is the guardrail policies attached to the organisation or a
// site: the limits of what anyone may do there.
func (c *Client) Guardrails(ctx context.Context) (*operator.GuardrailList, error) {
	return decoded[operator.GuardrailList](c.Operator.ListGuardrails(ctx))
}

// AttachGuardrail attaches a guardrail policy to the organisation's or a
// site's SRN.
func (c *Client) AttachGuardrail(ctx context.Context, policyID, target string) (*operator.Guardrail, error) {
	return decoded[operator.Guardrail](c.Operator.AttachGuardrail(ctx,
		operator.GuardrailInput{PolicyId: policyID, Target: target}))
}

// DetachGuardrail detaches a guardrail policy from a target SRN.
func (c *Client) DetachGuardrail(ctx context.Context, policyID, target string) error {
	return closed(checked(c.Operator.DetachGuardrail(ctx, policyID, &operator.DetachGuardrailParams{Target: target})))
}

// AccessSettings is the sign-in rules; its Version is the basedOn a change
// to them names.
func (c *Client) AccessSettings(ctx context.Context) (*operator.AccessSettings, error) {
	return decoded[operator.AccessSettings](c.Operator.GetAccessSettings(ctx))
}

// UpdateAccessSettings changes the sign-in rules.
func (c *Client) UpdateAccessSettings(
	ctx context.Context, basedOn int, in operator.AccessSettingsInput,
) (*operator.AccessSettings, error) {
	return decoded[operator.AccessSettings](c.Operator.UpdateAccessSettings(ctx,
		&operator.UpdateAccessSettingsParams{BasedOn: basedOn}, in))
}

// SimulatePolicy decides each action on each resource as a principal
// would be, and says why.
func (c *Client) SimulatePolicy(ctx context.Context, in api.SimulationInput) (*api.Simulation, error) {
	return decoded[api.Simulation](c.API.SimulatePolicy(ctx,
		&api.SimulatePolicyParams{XSpaceweave: api.SimulatePolicyParamsXSpaceweaveN1}, in))
}

// Actions is the catalogue policies are written against: every action,
// the resource types and their SRN formats, and the condition keys.
func (c *Client) Actions(ctx context.Context) (*api.ActionCatalogue, error) {
	return decoded[api.ActionCatalogue](c.API.ListActions(ctx))
}
