package kernel

import (
	"context"
	"fmt"
	"slices"
)

// Capability is one thing a principal may do. Roles bundle them.
type Capability string

// Capabilities. Each names the actions it allows; nothing else grants them.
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
	// Capabilities are what p may do everywhere: what it holds on the
	// organisation, which every place and plan sits beneath.
	Capabilities []Capability
	// Somewhere are the capabilities p holds on at least one place or plan,
	// and so includes Capabilities. Routes let such a principal through and
	// the handler asks about the very record, so holding plans.edit on one
	// floor reaches the edit routes without reaching other floors' plans.
	Somewhere []Capability
	// TokenID is the token used, when Via is ViaToken.
	TokenID string
}

// Has reports whether p may do c.
func (p Principal) Has(c Capability) bool { return slices.Contains(p.Capabilities, c) }

// HoldsSomewhere reports whether p may do c to at least one record.
func (p Principal) HoldsSomewhere(c Capability) bool {
	return p.Has(c) || slices.Contains(p.Somewhere, c)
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
