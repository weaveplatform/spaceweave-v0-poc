package core

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// SchemaVersion changes whenever the meaning of a stored relationship
// changes, so a reader of exported tuples knows which rules they were
// written under.
const SchemaVersion = 1

// placeCaps are what can be done to a place or plan; the rest exist only on
// the organisation, so a role granted on a site that bundles people
// administration grants nothing there.
var placeCaps = []api.Capability{api.PlansView, api.PlansEdit, api.PlansReview, api.PlacesManage}

var planCaps = []api.Capability{api.PlansView, api.PlansEdit, api.PlansReview}

// Types is every object type and where it sits. A plan's parent is the floor
// it is assigned to, and the organisation while it is on none.
func Types() []api.TypeDef {
	return []api.TypeDef{
		{Name: api.TypeOrganisation, Parents: []string{}, Permissions: slices.Clone(api.Capabilities)},
		{Name: api.TypeSite, Parents: []string{api.TypeOrganisation}, Permissions: slices.Clone(placeCaps)},
		{Name: api.TypeBuilding, Parents: []string{api.TypeSite}, Permissions: slices.Clone(placeCaps)},
		{Name: api.TypeFloor, Parents: []string{api.TypeBuilding}, Permissions: slices.Clone(placeCaps)},
		{Name: api.TypePlan, Parents: []string{api.TypeFloor, api.TypeOrganisation}, Permissions: slices.Clone(planCaps)},
		{Name: api.TypeGroup, Parents: []string{}, Permissions: []api.Capability{}},
	}
}

// Permissions are what can be done to an object of type typ.
func Permissions(typ string) []api.Capability {
	for _, t := range Types() {
		if t.Name == typ {
			return t.Permissions
		}
	}
	return nil
}

func isType(typ string) bool { return Permissions(typ) != nil }

var grantable = []string{api.TypeOrganisation, api.TypeSite, api.TypeBuilding, api.TypeFloor, api.TypePlan}

var roleSubjects = []string{api.TypeUser, api.TypeGroup + "#" + api.RelMember, api.TypeApplication}

// Relations is every relation: the roles, built-in and custom, which can be
// held on any place or plan; the structural ones; and each capability,
// which an application token holds directly on the organisation.
func Relations(roles []api.Role) []api.RelationDef {
	out := make([]api.RelationDef, 0, len(roles)+3+len(api.Capabilities))
	for _, r := range roles {
		out = append(out, api.RelationDef{
			ID: r.ID, Name: r.Name, Description: r.Description, BuiltIn: r.BuiltIn,
			Grants: slices.Clone(r.Capabilities), On: slices.Clone(grantable), Subjects: slices.Clone(roleSubjects),
		})
	}
	out = append(out,
		api.RelationDef{
			ID: api.RelOwner, Name: "Owner", BuiltIn: true, Grants: []api.Capability{api.PlansView},
			Description: "Uploaded the plan: sees it always and edits it while it is a draft",
			On:          []string{api.TypePlan}, Subjects: []string{api.TypeUser},
		},
		api.RelationDef{
			ID: api.RelMember, Name: "Member", BuiltIn: true, Grants: []api.Capability{},
			Description: "Is in the group, so holds whatever the group holds",
			On:          []string{api.TypeGroup}, Subjects: []string{api.TypeUser, api.TypeGroup + "#" + api.RelMember},
		},
		api.RelationDef{
			ID: api.RelParent, Name: "Parent", BuiltIn: true, Grants: []api.Capability{},
			Description: "Sits in this place, so what is held there is held here; kept from the places",
			On:          []string{api.TypeSite, api.TypeBuilding, api.TypeFloor, api.TypePlan},
			Subjects:    []string{api.TypeOrganisation, api.TypeSite, api.TypeBuilding, api.TypeFloor},
		},
	)
	for _, c := range api.Capabilities {
		out = append(out, api.RelationDef{
			ID: string(c), Name: c.Describe(), BuiltIn: true, Grants: []api.Capability{c},
			Description: "This capability alone, everywhere",
			On:          []string{api.TypeOrganisation}, Subjects: slices.Clone(roleSubjects),
		})
	}
	return out
}

// Object is the parts of "type:id".
func Object(s string) (typ, id string, ok bool) {
	typ, id, ok = strings.Cut(s, ":")
	return typ, id, ok && typ != "" && id != "" && !strings.ContainsAny(id, "#: \t")
}

// Subject is the parts of "type:id" or "type:id#relation".
func Subject(s string) (typ, id, rel string, ok bool) {
	obj, rel, hasRel := strings.Cut(s, "#")
	typ, id, ok = Object(obj)
	if hasRel && rel == "" {
		ok = false
	}
	return typ, id, rel, ok
}

var groupID = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

var notGroupID = regexp.MustCompile(`[^a-z0-9]+`)

// GroupID is the group a provider's group name fills: its lowercase letters
// and digits, with a hyphen for anything else, so "London Facilities" and
// "london-facilities@acme.com" each name one group an administrator can
// type. ok is false for a name with nothing of either.
func GroupID(name string) (string, bool) {
	id := strings.Trim(notGroupID.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(id) > 40 {
		id = strings.TrimRight(id[:40], "-")
	}
	return id, groupID.MatchString(id)
}

// CheckTuple lists what is wrong with a relationship an administrator
// gives. relations are the schema's.
func CheckTuple(t api.Tuple, relations []api.RelationDef, now time.Time) []string {
	var p []string
	typ, id, ok := Object(t.Object)
	if !ok || !isType(typ) {
		p = append(p, fmt.Sprintf("object %q must be type:id, with type one of %v", t.Object, grantable))
	}
	if typ == api.TypeGroup && !groupID.MatchString(id) {
		p = append(p, "a group's id is lowercase letters, digits and hyphens, at most 40")
	}
	sTyp, _, sRel, sOK := Subject(t.Subject)
	if !sOK {
		p = append(p, fmt.Sprintf("subject %q must be user:id, application:id or group:id#member", t.Subject))
	}
	kind := sTyp
	if sRel != "" {
		kind += "#" + sRel
	}
	i := slices.IndexFunc(relations, func(r api.RelationDef) bool { return r.ID == t.Relation })
	switch {
	case t.Relation == api.RelParent:
		p = append(p, "parents come from the places; move the place instead")
	case i < 0:
		p = append(p, fmt.Sprintf("relation %q does not exist", t.Relation))
	case ok && !slices.Contains(relations[i].On, typ):
		p = append(p, fmt.Sprintf("%s can be held on %s, not %s", relations[i].Name, strings.Join(relations[i].On, ", "), typ))
	case sOK && !slices.Contains(relations[i].Subjects, kind):
		p = append(p, fmt.Sprintf("%s can be held by %s, not %s", relations[i].Name, strings.Join(relations[i].Subjects, ", "), kind))
	}
	if t.Subject == t.Object+"#"+api.RelMember {
		p = append(p, "a group can't be a member of itself")
	}
	if t.ValidUntil != nil && !t.ValidUntil.After(now) {
		p = append(p, "it must end in the future")
	}
	return p
}

// String is a tuple as people read it.
func String(t api.Tuple) string { return t.Object + "#" + t.Relation + "@" + t.Subject }

// edge is one step of the graph: whoever is at the edge's tail is also at
// to, because of why.
type edge struct{ to, why string }

// Graph is the relationships as reachability: from each subject or
// object#relation to the object#relation sets it is in. Holding c on an
// object is reaching object#c. Cedar sees the same edges as entity
// parents, so its `in` and this graph's paths agree.
type Graph struct {
	out     map[string][]edge
	seen    map[string]bool // edges already added, as from>to
	parents map[string]string
	objects map[string]bool
}

// Build reads the relationships, as valid at now, through the schema.
func Build(relations []api.RelationDef, tuples []api.Tuple, now time.Time) *Graph {
	g := &Graph{out: map[string][]edge{}, seen: map[string]bool{}, parents: map[string]string{}, objects: map[string]bool{}}
	grants := map[string][]api.Capability{}
	for _, r := range relations {
		grants[r.ID] = r.Grants
	}
	g.objects[api.OrganisationObject] = true
	for _, t := range tuples {
		if t.ValidUntil != nil && !now.Before(*t.ValidUntil) {
			continue
		}
		typ, _, ok := Object(t.Object)
		if !ok {
			continue
		}
		g.objects[t.Object] = true
		why := String(t)
		if t.Relation == api.RelParent {
			g.parents[t.Object] = t.Subject
			g.objects[t.Subject] = true
			pTyp, _, _ := Object(t.Subject)
			for _, c := range Permissions(typ) {
				if slices.Contains(Permissions(pTyp), c) {
					g.add(t.Subject+"#"+string(c), t.Object+"#"+string(c), why)
				}
			}
			continue
		}
		set := t.Object + "#" + t.Relation
		g.add(t.Subject, set, why)
		for _, c := range grants[t.Relation] {
			if string(c) != t.Relation && slices.Contains(Permissions(typ), c) {
				g.add(set, t.Object+"#"+string(c), t.Relation+" grants "+string(c))
			}
		}
	}
	// A plan on no floor sits in the organisation, so what is held there
	// reaches it; its owner relationship alone mustn't cut it off.
	for o := range g.objects {
		if typ, _, _ := Object(o); typ == api.TypePlan && g.parents[o] == "" {
			for _, c := range planCaps {
				g.add(api.OrganisationObject+"#"+string(c), o+"#"+string(c), "plans on no floor sit in the organisation")
			}
		}
	}
	return g
}

func (g *Graph) add(from, to, why string) {
	key := from + ">" + to
	if g.seen[key] {
		return
	}
	g.seen[key] = true
	g.out[from] = append(g.out[from], edge{to: to, why: why})
}

// Parents is the sets node is directly in: its entity parents in Cedar.
func (g *Graph) Parents(node string) []string {
	out := make([]string, 0, len(g.out[node]))
	for _, e := range g.out[node] {
		out = append(out, e.to)
	}
	return out
}

// Objects is every object a relationship names.
func (g *Graph) Objects() []string {
	out := make([]string, 0, len(g.objects))
	for o := range g.objects {
		out = append(out, o)
	}
	slices.Sort(out)
	return out
}

// Target is the set holding c on object means being in. A plan no
// relationship names yet sits in the organisation, so it is reached through
// the organisation's set.
func (g *Graph) Target(c api.Capability, object string) string {
	if !g.objects[object] {
		if typ, _, _ := Object(object); typ == api.TypePlan {
			return api.OrganisationObject + "#" + string(c)
		}
	}
	return object + "#" + string(c)
}

type step struct{ from, why string }

// walk is every node reachable from start, each with the step it was first
// reached by, so a path back to start is the shortest.
func (g *Graph) walk(start string) map[string]step {
	prev := map[string]step{start: {}}
	queue := []string{start}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, e := range g.out[n] {
			if _, done := prev[e.to]; !done {
				prev[e.to] = step{from: n, why: e.why}
				queue = append(queue, e.to)
			}
		}
	}
	return prev
}

// Reaches is whether from is to, or is in to's set by some path.
func (g *Graph) Reaches(from, to string) bool {
	_, ok := g.walk(from)[to]
	return ok
}

func path(prev map[string]step, start, end string) []string {
	var out []string
	for n := end; n != start; n = prev[n].from {
		out = append(out, prev[n].why)
	}
	slices.Reverse(out)
	return out
}

// OwnerEditsDraft says whether the owner rule applies: an owner edits their
// plan only while it is a draft, so approving it hands it to the editors.
func OwnerEditsDraft(c api.Capability, object string, attrs api.Attrs) bool {
	typ, _, _ := Object(object)
	return c == api.PlansEdit && typ == api.TypePlan && attrs["status"] == "draft"
}

// Explain is whether subject reaches c on object, with the path. Cedar
// decides; this is how the decision is shown, and the agreement test keeps
// the two the same.
func (g *Graph) Explain(subject string, c api.Capability, object string, attrs api.Attrs) api.Decision {
	prev := g.walk(subject)
	if _, ok := prev[g.Target(c, object)]; ok {
		return api.Decision{Allowed: true, Path: path(prev, subject, g.Target(c, object))}
	}
	owner := object + "#" + api.RelOwner
	if _, ok := prev[owner]; ok && OwnerEditsDraft(c, object, attrs) {
		return api.Decision{Allowed: true, Path: append(path(prev, subject, owner), "owners edit their own draft")}
	}
	return api.Decision{Path: []string{}}
}

// Holds is the capabilities subject reaches on each object.
func (g *Graph) Holds(subject string) map[string][]api.Capability {
	out := map[string][]api.Capability{}
	for n := range g.walk(subject) {
		obj, rel, ok := strings.Cut(n, "#")
		if ok && slices.Contains(api.Capabilities, api.Capability(rel)) {
			out[obj] = append(out[obj], api.Capability(rel))
		}
	}
	for o := range out {
		slices.SortFunc(out[o], func(a, b api.Capability) int {
			return slices.Index(api.Capabilities, a) - slices.Index(api.Capabilities, b)
		})
	}
	return out
}

// WhatCan is every object subject reaches c on, each with its path.
func (g *Graph) WhatCan(subject string, c api.Capability) []api.Reach {
	prev := g.walk(subject)
	out := []api.Reach{}
	for _, o := range g.Objects() {
		if _, ok := prev[o+"#"+string(c)]; ok {
			out = append(out, api.Reach{Object: o, Path: path(prev, subject, o+"#"+string(c))})
		}
	}
	return out
}

// WhoCan is every subject (person, application, group or anyone) that
// reaches c on object, each with its path, found by walking the edges
// backwards from the target.
func (g *Graph) WhoCan(object string, c api.Capability) []api.Reach {
	in := map[string][]edge{}
	for from, es := range g.out {
		for _, e := range es {
			in[e.to] = append(in[e.to], edge{to: from, why: e.why})
		}
	}
	target := g.Target(c, object)
	next := map[string]step{target: {}}
	queue := []string{target}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, e := range in[n] {
			if _, done := next[e.to]; !done {
				next[e.to] = step{from: n, why: e.why}
				queue = append(queue, e.to)
			}
		}
	}
	out := []api.Reach{}
	for n := range next {
		typ, _, rel, _ := Subject(n)
		if typ == api.TypeUser || typ == api.TypeApplication || typ == api.TypeAnonymous ||
			typ == api.TypeGroup && rel == api.RelMember {
			var p []string
			for m := n; m != target; m = next[m].from {
				p = append(p, next[m].why)
			}
			out = append(out, api.Reach{Subject: n, Path: p})
		}
	}
	slices.SortFunc(out, func(a, b api.Reach) int { return strings.Compare(a.Subject, b.Subject) })
	return out
}
