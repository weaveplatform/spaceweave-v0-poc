// Package authz decides, with Cedar, whether a principal may use a
// capability at a place. Every permission comes from a role assignment: each
// of the principal's grants is compiled into one Cedar permit whose id is
// the assignment's, so the decision's reasons name the assignments that
// allowed it. Places are Cedar entities whose parents are the places above
// them, so a grant at a site reaches its buildings and floors through
// Cedar's in.
//
// cedar-go has no policy templates (its README lists them as not yet
// supported), which is what a scoped assignment would otherwise be; a
// policy per grant, built from its AST for each request, is the same shape.
//
// It does no I/O: the caller supplies the principal, the place tree and the
// time.
package authz

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/ast"
	"github.com/cedar-policy/cedar-go/types"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// ErrEvaluation is a policy Cedar could not evaluate. It denies: a broken
// grant must never fail open.
var ErrEvaluation = errors.New("authorization policy failed to evaluate")

// Entity types. Their names are part of no contract; they only have to agree
// between the policies and the entities built here.
var placeTypes = map[kernel.PlaceKind]types.EntityType{
	kernel.PlaceOrganisation: "Organisation",
	kernel.PlaceSite:         "Site",
	kernel.PlaceBuilding:     "Building",
	kernel.PlaceFloor:        "Floor",
}

var principalTypes = map[kernel.Kind]types.EntityType{
	kernel.KindUser:        "User",
	kernel.KindApplication: "Application",
	kernel.KindAnonymous:   "Anonymous",
}

func placeUID(p kernel.Place) types.EntityUID {
	return types.NewEntityUID(placeTypes[p.Kind], types.String(p.ID))
}

func principalUID(p kernel.Principal) types.EntityUID {
	t, ok := principalTypes[p.Kind]
	if !ok {
		t = principalTypes[kernel.KindAnonymous]
	}
	return types.NewEntityUID(t, types.String(p.ID))
}

func groupUID(g string) types.EntityUID { return types.NewEntityUID("Group", types.String(g)) }

func actionUID(c kernel.Capability) types.EntityUID {
	return types.NewEntityUID("Action", types.String(c))
}

// Policy is the Cedar policy a grant compiles to, for capability c, or nil
// when the grant doesn't include c.
func Policy(p kernel.Principal, g kernel.Grant, c kernel.Capability) *ast.Policy {
	if !slices.Contains(g.Capabilities, c) {
		return nil
	}
	pol := ast.Permit().
		Annotate("assignment", types.String(g.ID)).
		Annotate("role", types.String(g.Role)).
		ActionEq(actionUID(c)).
		ResourceIn(placeUID(g.Scope))
	if g.Group != "" {
		pol = pol.PrincipalIn(groupUID(g.Group))
	} else {
		pol = pol.PrincipalEq(principalUID(p))
	}
	// Times are Unix milliseconds, as the database keeps them; a long
	// comparison needs no extension and can't misread a time zone.
	now := ast.Context().Access("now")
	switch {
	case g.From != nil && g.Until != nil:
		pol = pol.When(now.GreaterThanOrEqual(ast.Long(g.From.UnixMilli())).And(now.LessThan(ast.Long(g.Until.UnixMilli()))))
	case g.From != nil:
		pol = pol.When(now.GreaterThanOrEqual(ast.Long(g.From.UnixMilli())))
	case g.Until != nil:
		pol = pol.When(now.LessThan(ast.Long(g.Until.UnixMilli())))
	}
	return pol
}

// Policies are the policy set for one request: one permit per grant that
// includes c. Nothing else is in it, so with no grant the answer is Cedar's
// default deny.
func Policies(p kernel.Principal, c kernel.Capability) *cedar.PolicySet {
	set := cedar.NewPolicySet()
	for _, g := range p.Grants {
		if pol := Policy(p, g, c); pol != nil {
			set.Add(cedar.PolicyID(g.ID), cedar.NewPolicyFromAST(pol))
		}
	}
	return set
}

// Entities are the principal with its groups, and the place with its
// ancestors: all Cedar needs to follow in.
func Entities(p kernel.Principal, at kernel.Place, tree kernel.PlaceTree) cedar.EntityMap {
	m := cedar.EntityMap{}
	groups := make([]types.EntityUID, 0, len(p.Groups))
	for _, g := range p.Groups {
		uid := groupUID(g)
		groups = append(groups, uid)
		m[uid] = types.Entity{UID: uid}
	}
	self := principalUID(p)
	m[self] = types.Entity{UID: self, Parents: types.NewEntityUIDSet(groups...)}
	chain := tree.Chain(at)
	for i, place := range chain {
		uid := placeUID(place)
		e := types.Entity{UID: uid}
		if i+1 < len(chain) {
			e.Parents = types.NewEntityUIDSet(placeUID(chain[i+1]))
		}
		m[uid] = e
	}
	return m
}

// Decide is whether p may use c at the place at, now.
func Decide(p kernel.Principal, c kernel.Capability, at kernel.Place, tree kernel.PlaceTree, now time.Time) (kernel.Decision, error) {
	req := cedar.Request{
		Principal: principalUID(p),
		Action:    actionUID(c),
		Resource:  placeUID(at),
		Context:   types.NewRecord(types.RecordMap{"now": types.Long(now.UnixMilli())}),
	}
	ok, diag := cedar.Authorize(Policies(p, c), Entities(p, at, tree), req)
	if len(diag.Errors) > 0 {
		return kernel.Decision{Reasons: []string{}}, fmt.Errorf("%w: %s", ErrEvaluation, diag.Errors[0].Message)
	}
	d := kernel.Decision{Allowed: ok == cedar.Allow, Reasons: []string{}}
	if d.Allowed {
		for _, r := range diag.Reasons {
			d.Reasons = append(d.Reasons, string(r.PolicyID))
		}
		slices.Sort(d.Reasons)
	}
	return d, nil
}

// Scopes is everywhere p holds c now: what Decide would allow, as places,
// for filtering a list without asking Cedar once per row. A test checks
// the two agree.
func Scopes(p kernel.Principal, c kernel.Capability, tree kernel.PlaceTree, now time.Time) kernel.Scope {
	s := kernel.Scope{Tree: tree, Places: []kernel.Place{}}
	for _, g := range p.Grants {
		if !g.Current(now) || !slices.Contains(g.Capabilities, c) {
			continue
		}
		if g.Group != "" && !slices.Contains(p.Groups, g.Group) {
			continue
		}
		if g.Scope == kernel.Organisation {
			s.All = true
		}
		if !slices.Contains(s.Places, g.Scope) {
			s.Places = append(s.Places, g.Scope)
		}
	}
	return s
}

// Held is the capabilities p holds somewhere now, in canonical order: what
// a route checks before asking where.
func Held(grants []kernel.Grant, now time.Time) []kernel.Capability {
	out := []kernel.Capability{}
	for _, c := range kernel.Capabilities {
		if slices.ContainsFunc(grants, func(g kernel.Grant) bool {
			return g.Current(now) && slices.Contains(g.Capabilities, c)
		}) {
			out = append(out, c)
		}
	}
	return out
}
