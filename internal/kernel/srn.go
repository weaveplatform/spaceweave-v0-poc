package kernel

import (
	"regexp"
	"slices"
	"strings"
)

// SRN is a Spaceweave resource name, shaped like an AWS ARN:
// srn:spaceweave:<service>:<account>:<resource>. The account is empty
// except for policies Spaceweave itself manages, whose account is
// "spaceweave", as AWS-managed policies' is "aws". The resource part is a
// path, so a place's resources start with the place's own:
//
//	srn:spaceweave:places::site/lon/building/b1/floor/l3
//	srn:spaceweave:floorplans::site/lon/building/b1/floor/l3/plan/p1
type SRN string

// SRNPrefix starts every SRN.
const SRNPrefix = "srn:spaceweave:"

// srnShape is an SRN or an SRN pattern: four colons, a known service or a
// wildcard, and a resource made of path segments.
var srnShape = regexp.MustCompile(`^srn:spaceweave:([a-z*?]+):([a-z*?]*):([A-Za-z0-9_.:@${}*?/+=,-]+)$`)

// Parts are an SRN's service, account and resource, and whether it is
// shaped like one. A pattern (with * or ?) parses too.
func (s SRN) Parts() (service, account, resource string, ok bool) {
	m := srnShape.FindStringSubmatch(string(s))
	if m == nil {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}

// Service is the SRN's service, or "".
func (s SRN) Service() string { v, _, _, _ := s.Parts(); return v }

func srn(service, resource string) SRN { return SRN(SRNPrefix + service + "::" + resource) }

// IdentitySRN names an identity resource: user, group, policy, token or
// identity-provider, with its id. "settings" has none.
func IdentitySRN(kind ResourceType, id string) SRN {
	if id == "" {
		return srn("identity", string(kind))
	}
	return srn("identity", string(kind)+"/"+id)
}

// ManagedPolicySRN names a policy Spaceweave manages.
func ManagedPolicySRN(name string) SRN { return SRN(SRNPrefix + "identity:spaceweave:policy/" + name) }

// Fixed SRNs.
var (
	OrganisationSRN = srn("places", "organisation")
	BrandSRN        = srn("branding", "brand")
	RuntimeSRN      = srn("system", "runtime")
	SettingsSRN     = IdentitySRN(ResSettings, "")
	EventLogSRN     = srn("events", string(ResEventLog))
)

// SubscriptionSRN names an event subscription.
func SubscriptionSRN(id string) SRN { return srn("events", string(ResSubscription)+"/"+id) }

// MatchSRN reports whether pattern names s. * matches any run of
// characters, slashes included, as in IAM's resource element; matching is
// case-sensitive, as ARNs are. IAM's ? isn't supported: Cedar's like,
// which decides requests, has no single-character wildcard.
func MatchSRN(pattern string, s SRN) bool {
	if pattern == "*" {
		return true
	}
	return glob(pattern, string(s))
}

func glob(p, s string) bool {
	// Iterative matching with one backtrack point: linear enough for the
	// short strings SRNs are, and no regexp compiled per request.
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && p[pi] != '*' && p[pi] == s[si]:
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// PlaceKind is a level of the place tree.
type PlaceKind string

// Place kinds, from the top of the tree down.
const (
	PlaceOrganisation PlaceKind = "organisation"
	PlaceSite         PlaceKind = "site"
	PlaceBuilding     PlaceKind = "building"
	PlaceFloor        PlaceKind = "floor"
)

// Place is a node of the place tree.
type Place struct {
	Kind PlaceKind `json:"kind"`
	ID   string    `json:"id"`
}

// Organisation is the root of the place tree.
var Organisation = Place{Kind: PlaceOrganisation, ID: "default"}

// PlaceTree is the place hierarchy SRNs are made from: each place's
// parent, and the floor each plan is on.
type PlaceTree struct {
	Parent    map[Place]Place
	PlanFloor map[string]string
}

// Chain is p and its ancestors, nearest first, ending at the organisation.
// A place the tree doesn't know is taken to be directly under it.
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

// path is the resource path of p: site/x/building/y/... ("" for the
// organisation).
func (t PlaceTree) path(p Place) string {
	chain := t.Chain(p)
	var parts []string
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i].Kind != PlaceOrganisation {
			parts = append(parts, string(chain[i].Kind)+"/"+chain[i].ID)
		}
	}
	return strings.Join(parts, "/")
}

// PlaceSRN is p's SRN.
func (t PlaceTree) PlaceSRN(p Place) SRN {
	if p.Kind == PlaceOrganisation {
		return OrganisationSRN
	}
	return srn("places", t.path(p))
}

// PlanSRN is a floor plan's SRN: under its floor's path, or plan/<id>
// while it is on no floor.
func (t PlaceTree) PlanSRN(planID string) SRN {
	if f, ok := t.PlanFloor[planID]; ok {
		return srn("floorplans", t.path(Place{Kind: PlaceFloor, ID: f})+"/plan/"+planID)
	}
	return srn("floorplans", "plan/"+planID)
}

// TargetMatches reports whether s is in the subtree of the place target
// names: the organisation's covers everything, a site's every resource,
// of any service, whose path starts with that site's.
func TargetMatches(target SRN, s SRN) bool {
	if target == OrganisationSRN {
		return true
	}
	_, _, res, ok := target.Parts()
	_, _, sres, sok := s.Parts()
	return ok && sok && (sres == res || strings.HasPrefix(sres, res+"/"))
}
