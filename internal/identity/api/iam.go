package api

import (
	"context"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// PrincipalType is what a policy can be given to: a person, a group or an
// application token, as IAM's users, groups and roles.
type PrincipalType string

// Principal types.
const (
	PrincipalUser  PrincipalType = "user"
	PrincipalGroup PrincipalType = "group"
	PrincipalToken PrincipalType = "token"
)

// PrincipalTypes are the principal types.
var PrincipalTypes = []PrincipalType{PrincipalUser, PrincipalGroup, PrincipalToken}

// PrincipalRef names a principal.
type PrincipalRef struct {
	Type PrincipalType `json:"type"`
	ID   string        `json:"id"`
}

var principalResources = map[PrincipalType]kernel.ResourceType{
	PrincipalUser: kernel.ResUser, PrincipalGroup: kernel.ResGroup, PrincipalToken: kernel.ResToken,
}

// SRN is the principal's resource name.
func (r PrincipalRef) SRN() kernel.SRN { return kernel.IdentitySRN(principalResources[r.Type], r.ID) }

// PolicyType is who wrote a managed policy.
type PolicyType string

// Policy types, as AWS-managed and customer-managed.
const (
	PolicySpaceweave PolicyType = "spaceweave-managed"
	PolicyCustomer   PolicyType = "customer-managed"
)

// MaxPolicyVersions is how many versions a customer-managed policy keeps,
// as IAM's quota of five.
const MaxPolicyVersions = 5

// ManagedPolicy is a policy that can be attached: one Spaceweave manages,
// or one an administrator wrote. Its id is its name, which never changes.
type ManagedPolicy struct {
	ID              string            `json:"id"`
	SRN             kernel.SRN        `json:"srn"`
	Name            string            `json:"name"`
	Description     string            `json:"description"`
	Type            PolicyType        `json:"type"`
	Kind            kernel.PolicyKind `json:"kind"`
	DefaultVersion  string            `json:"defaultVersion"`
	Document        string            `json:"document"`
	AttachmentCount int               `json:"attachmentCount"`
	CreatedAt       time.Time         `json:"createdAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// PolicyVersion is one version of a customer-managed policy's document.
type PolicyVersion struct {
	Version   string    `json:"version"`
	IsDefault bool      `json:"isDefault"`
	Document  string    `json:"document"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
}

// PolicyInput creates a customer-managed policy.
type PolicyInput struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Kind        kernel.PolicyKind `json:"kind"`
	Document    string            `json:"document"`
}

// PolicyQuery filters the policy list.
type PolicyQuery struct {
	Type PolicyType
	Kind kernel.PolicyKind
}

// InlinePolicy is a policy embedded in one principal.
type InlinePolicy struct {
	Name      string    `json:"name"`
	Document  string    `json:"document"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Via is "direct", or "group:<id>" when it comes from a group.
	Via string `json:"via"`
}

// AttachedPolicy is a managed policy as a principal holds it.
type AttachedPolicy struct {
	ID   string     `json:"id"`
	SRN  kernel.SRN `json:"srn"`
	Name string     `json:"name"`
	Type PolicyType `json:"type"`
	// Via is "direct", or "group:<id>" when it comes from a group.
	Via string `json:"via"`
	// Fixed marks a built-in group's policy, which can't be detached.
	Fixed bool `json:"fixed,omitempty"`
}

// Permissions are everything that decides what a principal may do.
type Permissions struct {
	Principal PrincipalRef     `json:"principal"`
	SRN       kernel.SRN       `json:"srn"`
	Name      string           `json:"name"`
	Groups    []string         `json:"groups"`
	Attached  []AttachedPolicy `json:"attached"`
	Inline    []InlinePolicy   `json:"inline"`
	Boundary  *AttachedPolicy  `json:"boundary,omitempty"`
	// Actions are those some identity policy allows somewhere.
	Actions []kernel.Action `json:"actions"`
}

// PolicyEntity is something a policy is attached to.
type PolicyEntity struct {
	Principal *PrincipalRef `json:"principal,omitempty"`
	// Target is where a guardrail is attached.
	Target kernel.SRN `json:"target,omitempty"`
	Name   string     `json:"name"`
	// As is "permissions", "boundary" or "guardrail".
	As string `json:"as"`
}

// Guardrail is a guardrail policy attached to the organisation or a site.
type Guardrail struct {
	PolicyID   string     `json:"policyId"`
	PolicySRN  kernel.SRN `json:"policySrn"`
	Target     kernel.SRN `json:"target"`
	TargetName string     `json:"targetName"`
	AttachedAt time.Time  `json:"attachedAt"`
}

// SimulationInput asks how requests would be decided, as IAM's
// SimulatePrincipalPolicy.
type SimulationInput struct {
	Principal PrincipalRef `json:"principal"`
	Actions   []string     `json:"actions"`
	Resources []string     `json:"resources"`
	// CurrentTime replaces sw:CurrentTime, to test conditions; zero is now.
	CurrentTime time.Time `json:"currentTime"`
	// AuthMethod replaces sw:AuthMethod; empty is session for a person and
	// token for an application.
	AuthMethod string `json:"authMethod"`
}

// SimulationResult is one action on one resource.
type SimulationResult struct {
	Action   kernel.Action   `json:"action"`
	Resource kernel.SRN      `json:"resource"`
	Decision kernel.Decision `json:"decision"`
}

// Simulation is every result, and the Cedar the last request compiled to.
type Simulation struct {
	Results []SimulationResult `json:"results"`
	Cedar   map[string]string  `json:"cedar"`
}

// LastAccess is when a principal last had a request for an action allowed.
type LastAccess struct {
	Service string        `json:"service"`
	Action  kernel.Action `json:"action"`
	At      time.Time     `json:"at"`
}

// IAM is the policy administration: what IAM's console does.
type IAM interface {
	kernel.Authorizer
	Policies(ctx context.Context, q PolicyQuery) ([]ManagedPolicy, error)
	Policy(ctx context.Context, id string) (ManagedPolicy, error)
	CreatePolicy(ctx context.Context, in PolicyInput) (ManagedPolicy, error)
	DeletePolicy(ctx context.Context, id string) error
	PolicyVersions(ctx context.Context, id string) ([]PolicyVersion, error)
	PolicyVersion(ctx context.Context, id, version string) (PolicyVersion, error)
	// CreatePolicyVersion adds a version; with five already, it refuses.
	CreatePolicyVersion(ctx context.Context, id, document string, setDefault bool) (PolicyVersion, error)
	DeletePolicyVersion(ctx context.Context, id, version string) error
	SetDefaultPolicyVersion(ctx context.Context, id, version string) (ManagedPolicy, error)
	PolicyEntities(ctx context.Context, id string) ([]PolicyEntity, error)
	ValidatePolicy(ctx context.Context, document string, kind kernel.PolicyKind) ([]Finding, error)

	Permissions(ctx context.Context, p PrincipalRef) (Permissions, error)
	AttachPolicy(ctx context.Context, p PrincipalRef, policyID string) error
	DetachPolicy(ctx context.Context, p PrincipalRef, policyID string) error
	PutInlinePolicy(ctx context.Context, p PrincipalRef, name, document string) (InlinePolicy, error)
	DeleteInlinePolicy(ctx context.Context, p PrincipalRef, name string) error
	PutBoundary(ctx context.Context, p PrincipalRef, policyID string) error
	DeleteBoundary(ctx context.Context, p PrincipalRef) error

	Guardrails(ctx context.Context) ([]Guardrail, error)
	AttachGuardrail(ctx context.Context, policyID string, target kernel.SRN) (Guardrail, error)
	DetachGuardrail(ctx context.Context, policyID string, target kernel.SRN) error

	Simulate(ctx context.Context, in SimulationInput) (Simulation, error)
	LastAccessed(ctx context.Context, p PrincipalRef) ([]LastAccess, error)
	// Allowed is which of actions the caller may take on resource.
	Allowed(ctx context.Context, resource kernel.SRN, actions []kernel.Action) ([]kernel.Action, error)
}

// Finding is a validation finding.
type Finding struct {
	Severity  string `json:"severity"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Statement int    `json:"statement"`
	Sid       string `json:"sid,omitempty"`
}
