package kernel

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PlaceKind is a level of the place tree a role can be held at.
type PlaceKind string

// Place kinds, from the top of the tree down.
const (
	PlaceOrganisation PlaceKind = "organisation"
	PlaceSite         PlaceKind = "site"
	PlaceBuilding     PlaceKind = "building"
	PlaceFloor        PlaceKind = "floor"
)

// PlaceKinds are the kinds, top down.
var PlaceKinds = []PlaceKind{PlaceOrganisation, PlaceSite, PlaceBuilding, PlaceFloor}

// OrganisationID is the one organisation's id. It must match the Workplace
// module's, which stores it on every site.
const OrganisationID = "default"

// Place is a node of the place tree: the organisation, a site, a building
// or a floor.
type Place struct {
	Kind PlaceKind `json:"kind"`
	ID   string    `json:"id"`
}

// Organisation is the root of the place tree. A role held here holds
// everywhere, including places added later.
var Organisation = Place{Kind: PlaceOrganisation, ID: OrganisationID}

// String is how a scope is stored and sent: "org" for the organisation,
// which is what assignments made before scopes existed hold, and
// "<kind>:<id>" below it.
func (p Place) String() string {
	if p.Kind == PlaceOrganisation {
		return "org"
	}
	return string(p.Kind) + ":" + p.ID
}

// ParsePlace reads a scope written by String.
func ParsePlace(s string) (Place, bool) {
	if s == "org" {
		return Organisation, true
	}
	kind, id, ok := strings.Cut(s, ":")
	k := PlaceKind(kind)
	if !ok || id == "" || k == PlaceOrganisation || !slices.Contains(PlaceKinds, k) {
		return Place{}, false
	}
	return Place{Kind: k, ID: id}, true
}

// OrgOnly reports whether c only makes sense for the whole organisation:
// people, the brand, diagnostics and personal tokens aren't anywhere in the
// place tree, so holding them at a site would mean nothing, or worse, look
// as though it meant something.
func (c Capability) OrgOnly() bool {
	return c == IdentityManage || c == BrandingManage || c == SystemView || c == TokensOwn
}

// Grant is one role assignment as a request sees it: what it allows, where,
// and when. Every permission a principal has comes from a grant; there is
// nothing else.
type Grant struct {
	// ID names the assignment, so a decision can say which one allowed it.
	ID           string
	Role         string
	Capabilities []Capability
	Scope        Place
	// Group is set when the principal holds the grant through a group.
	Group string
	From  *time.Time
	Until *time.Time
}

// Current reports whether g is in force at now: from is inclusive, until
// exclusive, so a grant that ends at midnight is gone at midnight.
func (g Grant) Current(now time.Time) bool {
	return (g.From == nil || !now.Before(*g.From)) && (g.Until == nil || now.Before(*g.Until))
}

// PlaceTree is the place hierarchy authorization walks: each place's
// parent, and the floor each plan is on.
type PlaceTree struct {
	Parent    map[Place]Place
	PlanFloor map[string]string
}

// Chain is p and its ancestors, nearest first, ending at the organisation.
// A place the tree doesn't know is taken to be directly under the
// organisation, so an organisation-wide holder gets a proper "not found"
// from the handler, and nobody else reaches it.
func (t PlaceTree) Chain(p Place) []Place {
	out := []Place{p}
	for p != Organisation {
		parent, ok := t.Parent[p]
		if !ok || slices.Contains(out, parent) { // a cycle would be a bug elsewhere; stop rather than spin
			parent = Organisation
		}
		out = append(out, parent)
		p = parent
	}
	return out
}

// PlanPlace is where a plan is held from: its floor, or the organisation
// while it is on none, so only organisation-wide holders see a plan that
// isn't on a floor yet.
func (t PlaceTree) PlanPlace(planID string) Place {
	if f, ok := t.PlanFloor[planID]; ok {
		return Place{Kind: PlaceFloor, ID: f}
	}
	return Organisation
}

// Decision is the answer to one authorization question. Reasons are the
// ids of the grants that allowed it; a refusal has none.
type Decision struct {
	Allowed bool     `json:"allowed"`
	Reasons []string `json:"reasons"`
}

// Scope is everywhere a principal holds a capability.
type Scope struct {
	// All: held at the organisation, so everywhere.
	All    bool
	Places []Place
	Tree   PlaceTree
}

// Covers reports whether the capability is held at p: at p itself or at
// one of its ancestors.
func (s Scope) Covers(p Place) bool {
	if s.All {
		return true
	}
	for _, a := range s.Tree.Chain(p) {
		if slices.Contains(s.Places, a) {
			return true
		}
	}
	return false
}

// Reaches reports whether p is covered or is on the way to a covered
// place, so a list can show the site and building above the one floor
// someone may see.
func (s Scope) Reaches(p Place) bool {
	if s.Covers(p) {
		return true
	}
	for _, held := range s.Places {
		if slices.Contains(s.Tree.Chain(held), p) {
			return true
		}
	}
	return false
}

// Authorizer answers whether the request's principal may use a capability
// at a place. Identity implements it; other modules only ask.
type Authorizer interface {
	Authorize(ctx context.Context, c Capability, at Place) (Decision, error)
	Scopes(ctx context.Context, c Capability) (Scope, error)
}

type authorizerKey struct{}

// WithAuthorizer is ctx carrying a.
func WithAuthorizer(ctx context.Context, a Authorizer) context.Context {
	return context.WithValue(ctx, authorizerKey{}, a)
}

// AuthorizerFrom is the authorizer ctx carries.
func AuthorizerFrom(ctx context.Context) (Authorizer, bool) {
	a, ok := ctx.Value(authorizerKey{}).(Authorizer)
	return a, ok
}

// ScopesOf is where the request's principal holds c, for filtering lists.
// Without an authorizer it is everywhere or nowhere, by Has; with no
// principal either, the call isn't a request at all (a command, or a
// module's own test) and nothing is filtered.
func ScopesOf(ctx context.Context, c Capability) (Scope, error) {
	if a, ok := AuthorizerFrom(ctx); ok {
		s, err := a.Scopes(ctx, c)
		if err != nil {
			return Scope{}, fmt.Errorf("scopes: %w", err)
		}
		return s, nil
	}
	p, ok := PrincipalFrom(ctx)
	return Scope{All: !ok || p.Has(c)}, nil
}
