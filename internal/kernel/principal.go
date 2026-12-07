package kernel

import (
	"context"
	"fmt"
	"slices"
)

// Capability is a coarse bundle of actions: what a role (a group) was
// made of before policies, kept so a group can still be described by
// ticking boxes. A group's capabilities become an inline policy allowing
// their actions everywhere; nothing is decided by capability any more.
type Capability string

// Capabilities, each the actions in CapabilityActions.
const (
	PlansView      Capability = "plans.view"      // see approved floor plans and places
	PlansEdit      Capability = "plans.edit"      // upload, lay out, retrace and delete plans
	PlansReview    Capability = "plans.review"    // approve or send back drafts
	PlacesManage   Capability = "places.manage"   // the organisation, sites, buildings and floors
	BrandingManage Capability = "branding.manage" // the brand
	IdentityManage Capability = "identity.manage" // people, roles, sign-in and application tokens
	SystemView     Capability = "system.view"     // runtime diagnostics
	TokensOwn      Capability = "tokens.own"      // personal tokens for one's own tools
)

// Capabilities are every capability, in the order forms list them.
var Capabilities = []Capability{
	PlansView, PlansEdit, PlansReview, PlacesManage, BrandingManage, IdentityManage, SystemView, TokensOwn,
}

// Describe is a capability in words.
func (c Capability) Describe() string {
	return map[Capability]string{
		PlansView:      "See approved floor plans and the places they are on",
		PlansEdit:      "Upload, lay out, retrace and delete floor plans",
		PlansReview:    "Approve floor plans or send them back",
		PlacesManage:   "Change the organisation, its sites, buildings and floors",
		BrandingManage: "Change the brand",
		IdentityManage: "Manage people, roles, sign-in and application tokens",
		SystemView:     "See runtime diagnostics",
		TokensOwn:      "Create personal tokens for tools such as spaceweavectl",
	}[c]
}

// CapabilityActions are the action patterns each capability allows.
// tokens.own is the caller's own tokens only: ${sw:PrincipalId} is
// replaced with the caller's id when the policy is compiled.
var CapabilityActions = map[Capability][]string{
	PlansView:      {"floorplans:Get*", "floorplans:List*", "places:Get*", "places:List*"},
	PlansEdit:      {"floorplans:UploadFloorPlan", "floorplans:UpdateFloorPlan", "floorplans:RetraceFloorPlan", "floorplans:DeleteFloorPlan", "floorplans:ExportFloorPlans"},
	PlansReview:    {"floorplans:ApproveFloorPlan", "floorplans:RejectFloorPlan"},
	PlacesManage:   {"places:*"},
	BrandingManage: {"branding:*"},
	IdentityManage: {"identity:*"},
	SystemView:     {"system:*"},
	TokensOwn:      {"identity:*PersonalToken*"},
}

// CapabilityResource is the resource a capability's actions apply to.
func CapabilityResource(c Capability) string {
	if c == TokensOwn {
		return "srn:spaceweave:identity::user/${sw:PrincipalId}"
	}
	return "*"
}

// CapabilityDocument is the policy a set of capabilities amounts to.
func CapabilityDocument(cs []Capability) Document {
	d := Document{Version: PolicyVersion}
	for _, c := range cs {
		d.Statement = append(d.Statement, Statement{
			Sid: capitalSid(c), Effect: Allow, Action: StringList(CapabilityActions[c]), Resource: StringList{CapabilityResource(c)},
		})
	}
	return d
}

func capitalSid(c Capability) string {
	out := []byte{}
	up := true
	for _, r := range []byte(c) {
		if r == '.' {
			up = true
			continue
		}
		if up && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		up = false
		out = append(out, r)
	}
	return string(out)
}

// Kind is what a principal is.
type Kind string

// Kinds.
const (
	KindUser        Kind = "user"
	KindApplication Kind = "application"
	KindAnonymous   Kind = "anonymous"
)

// Via is how a principal proved who it is.
type Via string

// Ways in.
const (
	ViaSession   Via = "session"
	ViaToken     Via = "token"
	ViaAnonymous Via = "anonymous"
)

// Principal is who is making a request and what they may do now. A
// personal token's principal is its owner, so the token never outlives the
// owner's access; an application's is the application's own.
type Principal struct {
	ID    string
	Kind  Kind
	Name  string
	Email string
	Via   Via
	// Capabilities are the capabilities all of whose actions are in
	// Actions, for pages that still think in capabilities.
	Capabilities []Capability
	// Policies are every identity policy the principal holds, attached,
	// inline or through its groups, and its permissions boundary. Guardrails
	// are the organisation's, read when a request is decided.
	Policies []Policy
	// Groups are the ids of the groups the principal is in.
	Groups []string
	// Actions are those some identity policy allows somewhere, ignoring
	// resources, conditions, denies and ceilings: what a page may offer and
	// a route checks before the real decision. Never a decision itself.
	Actions []Action
	// TokenID is the token used, when Via is ViaToken.
	TokenID string
}

// Has reports whether p may do some of c somewhere.
func (p Principal) Has(c Capability) bool { return slices.Contains(p.Capabilities, c) }

// May reports whether some identity policy of p's allows a somewhere: the
// coarse check, never the decision.
func (p Principal) May(a Action) bool { return slices.Contains(p.Actions, a) }

// SRN is the principal's resource name, which policies and conditions use.
func (p Principal) SRN() SRN {
	switch p.Kind {
	case KindUser:
		return IdentitySRN(ResUser, p.ID)
	case KindApplication:
		return IdentitySRN(ResToken, p.ID)
	default:
		return SRN(SRNPrefix + "identity::anonymous")
	}
}

// Actor names p for an audit trail.
func (p Principal) Actor() string {
	switch p.Kind {
	case KindUser:
		return "user:" + p.ID
	case KindApplication:
		return "application:" + p.ID
	default:
		return string(p.Kind)
	}
}

type principalKey struct{}

// WithPrincipal is ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom is the principal ctx carries; ok is false when there is
// none, which only code outside a request should see.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Require is ErrUnauthenticated when ctx carries no signed-in principal
// that may do c, and ErrForbidden when a signed-in one may not.
func Require(ctx context.Context, c Capability) error {
	p, ok := PrincipalFrom(ctx)
	switch {
	case !ok || p.Kind == KindAnonymous && !p.Has(c):
		return ErrUnauthenticated
	case !p.Has(c):
		return fmt.Errorf("%w: needs %s", ErrForbidden, c)
	}
	return nil
}
