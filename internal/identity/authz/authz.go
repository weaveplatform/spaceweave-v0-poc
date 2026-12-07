// Package authz decides with Cedar. The relationship graph is handed to
// Cedar as entities: every subject and every object#relation set is an
// entity whose parents are the sets it is in, so "principal in
// resource.sets[c]" is exactly "the principal reaches c on the resource".
// The policies are fixed text generated from the capabilities, never
// written by administrators: relationships are the data, Cedar the engine.
package authz

import (
	"fmt"
	"strings"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/types"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

// Policy ids, named in decisions and the audit trail.
const (
	OwnerPolicy     = "owner-edits-own-draft"
	AnonymousPolicy = "anonymous-only-views"
	grantPrefix     = "grant:"
)

// Text is the policy set as Cedar source.
func Text() string {
	var b strings.Builder
	for _, c := range api.Capabilities {
		// The set to reach is an attribute, not a fixed entity, so one
		// policy serves every object: the authorizer points it at the
		// object's own set.
		fmt.Fprintf(&b, "@id(%q)\npermit (principal, action == Action::%q, resource)\nwhen { principal in resource.sets[%q] };\n\n",
			grantPrefix+string(c), string(c), string(c))
	}
	fmt.Fprintf(&b, "@id(%q)\npermit (principal, action == Action::%q, resource is Plan)\nwhen { principal in resource.owner && resource.status == \"draft\" };\n\n",
		OwnerPolicy, string(api.PlansEdit))
	// A guardrail, not a grant: even if someone relates anonymous:* to a
	// stronger relation, someone not signed in can only look.
	fmt.Fprintf(&b, "@id(%q)\nforbid (principal is Anonymous, action, resource)\nunless { action == Action::%q };\n",
		AnonymousPolicy, string(api.PlansView))
	return b.String()
}

// Policies is the compiled policy set, each policy under its @id.
func Policies() (*cedar.PolicySet, error) {
	list, err := cedar.NewPolicyListFromBytes("spaceweave.cedar", []byte(Text()))
	if err != nil {
		return nil, fmt.Errorf("compile policies: %w", err)
	}
	set := cedar.NewPolicySet()
	for _, p := range list {
		set.Add(cedar.PolicyID(p.Annotations()["id"]), p)
	}
	return set, nil
}

// Authorizer decides for one read of the relationships.
type Authorizer struct {
	policies *cedar.PolicySet
	graph    *core.Graph
}

// New decides over graph with policies.
func New(policies *cedar.PolicySet, graph *core.Graph) *Authorizer {
	return &Authorizer{policies: policies, graph: graph}
}

var kinds = map[string]types.EntityType{
	api.TypeUser: "User", api.TypeApplication: "Application", api.TypeAnonymous: "Anonymous",
	api.TypeOrganisation: "Organisation", api.TypeSite: "Site", api.TypeBuilding: "Building",
	api.TypeFloor: "Floor", api.TypePlan: "Plan", api.TypeGroup: "Group",
}

// setType is the entity type of every object#relation set.
const setType types.EntityType = "Set"

func uid(node string) types.EntityUID {
	if strings.Contains(node, "#") {
		return types.NewEntityUID(setType, types.String(node))
	}
	typ, id, _ := core.Object(node)
	return types.NewEntityUID(kinds[typ], types.String(id))
}

func node(u types.EntityUID) string {
	if u.Type == setType {
		return string(u.ID)
	}
	for typ, k := range kinds {
		if k == u.Type {
			return typ + ":" + string(u.ID)
		}
	}
	return ""
}

// entities serves Cedar the graph lazily: an entity is built when Cedar
// walks to it, so a check reads only the sets on the principal's way up.
type entities struct {
	graph    *core.Graph
	resource types.Entity
}

func (e entities) Get(u types.EntityUID) (types.Entity, bool) {
	if u == e.resource.UID {
		return e.resource, true
	}
	n := node(u)
	if n == "" {
		return types.Entity{}, false
	}
	parents := e.graph.Parents(n)
	ids := make([]types.EntityUID, len(parents))
	for i, p := range parents {
		ids[i] = uid(p)
	}
	return types.Entity{UID: u, Parents: types.NewEntityUIDSet(ids...)}, true
}

// Check is whether subject may do c to object. Cedar decides; the graph
// gives the path shown with an allow.
func (a *Authorizer) Check(subject string, c api.Capability, object string, attrs api.Attrs) api.Decision {
	sets := types.RecordMap{}
	for _, cap := range api.Capabilities {
		sets[types.String(cap)] = uid(a.graph.Target(cap, object))
	}
	res := types.Entity{UID: uid(object), Attributes: types.NewRecord(types.RecordMap{
		"sets":   types.NewRecord(sets),
		"owner":  uid(object + "#" + api.RelOwner),
		"status": types.String(attrs["status"]),
	})}
	decision, diag := cedar.Authorize(a.policies, entities{graph: a.graph, resource: res}, cedar.Request{
		Principal: uid(subject),
		Action:    types.NewEntityUID("Action", types.String(c)),
		Resource:  res.UID,
		Context:   types.NewRecord(nil),
	})
	// Cedar skips a policy that errors; a skipped forbid would be an allow
	// nobody meant, so any error is a deny.
	if len(diag.Errors) > 0 {
		return api.Decision{Path: []string{}, Policy: "error: " + diag.Errors[0].Message}
	}
	policy := ""
	if len(diag.Reasons) > 0 {
		policy = string(diag.Reasons[0].PolicyID)
	}
	if decision != cedar.Allow {
		return api.Decision{Path: []string{}, Policy: policy}
	}
	d := a.graph.Explain(subject, c, object, attrs)
	d.Allowed, d.Policy = true, policy
	return d
}
