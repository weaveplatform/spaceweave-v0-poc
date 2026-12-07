// Package authz decides requests with Cedar, following AWS's policy
// evaluation logic: deny by default; an explicit Deny in any policy wins;
// otherwise an identity policy must Allow; and the answer is then narrowed
// by the principal's permissions boundary and by the guardrails on the
// resource's path, each of which must also allow it.
//
// Each IAM statement compiles to one Cedar policy: Allow to permit and
// Deny to forbid, with Action wildcards expanded against the catalogue
// and Resource patterns as like on resource.srn. A boundary or guardrail
// level compiles to forbid ... unless { one of its Allows matches }, the
// ceiling. Conditions read the request's context. Every compiled policy
// is annotated with the statement it came from, so a decision names the
// policy, version and Sid that made it.
//
// It does no I/O: the caller supplies the principal's policies, the
// guardrails and the time.
package authz

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/ast"
	"github.com/cedar-policy/cedar-go/types"

	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// ErrEvaluation is a policy Cedar could not evaluate. It denies.
var ErrEvaluation = errors.New("authorization policy failed to evaluate")

// ErrCompile is a statement the compiler can't turn into Cedar. Validation
// refuses such statements before they are stored, so it means a stored
// document predates a grammar change; the request is denied.
var ErrCompile = errors.New("policy statement can't be compiled")

// Request is one authorization question.
type Request struct {
	Principal  kernel.Principal
	Guardrails []kernel.Policy
	Action     kernel.Action
	Resource   kernel.SRN
	Now        time.Time
	Secure     bool
}

var principalTypes = map[kernel.Kind]types.EntityType{
	kernel.KindUser:        "User",
	kernel.KindApplication: "Application",
	kernel.KindAnonymous:   "Anonymous",
}

func principalUID(p kernel.Principal) types.EntityUID {
	t, ok := principalTypes[p.Kind]
	if !ok {
		t = principalTypes[kernel.KindAnonymous]
	}
	return types.NewEntityUID(t, types.String(p.ID))
}

func actionUID(a kernel.Action) types.EntityUID { return types.NewEntityUID("Action", types.String(a)) }

func resourceUID(s kernel.SRN) types.EntityUID {
	return types.NewEntityUID("Resource", types.String(s))
}

// pattern is an SRN pattern as a Cedar like pattern: * the wildcard,
// everything else literal.
func pattern(p string) types.Pattern {
	parts := strings.Split(p, "*")
	comps := make([]any, 0, 2*len(parts))
	for i, part := range parts {
		if i > 0 {
			comps = append(comps, types.Wildcard{})
		}
		if part != "" {
			comps = append(comps, part)
		}
	}
	return types.NewPattern(comps...)
}

func or(nodes []ast.Node) ast.Node {
	out := nodes[0]
	for _, n := range nodes[1:] {
		out = out.Or(n)
	}
	return out
}

func and(nodes []ast.Node) (ast.Node, bool) {
	if len(nodes) == 0 {
		return ast.Node{}, false
	}
	out := nodes[0]
	for _, n := range nodes[1:] {
		out = out.And(n)
	}
	return out, true
}

// resources is the statement's Resource as a condition, or false when it
// is "*", which needs none.
func resources(s kernel.Statement, principalID string) (ast.Node, bool) {
	if slices.Contains(s.Resource, "*") {
		return ast.Node{}, false
	}
	nodes := make([]ast.Node, len(s.Resource))
	for i, r := range s.Resource {
		nodes[i] = ast.Resource().Access("srn").Like(pattern(policy.Substitute(r, principalID)))
	}
	return or(nodes), true
}

// contextNames are the condition keys as context attributes.
var contextNames = map[string]types.String{
	"sw:currenttime":     "now",
	"sw:principaltype":   "principalType",
	"sw:authmethod":      "authMethod",
	"sw:principalsrn":    "principalSrn",
	"sw:principalgroups": "principalGroups",
	"sw:securetransport": "secureTransport",
}

func stringSet(vs []string) ast.Node {
	nodes := make([]ast.Node, len(vs))
	for i, v := range vs {
		nodes[i] = ast.String(v)
	}
	return ast.Set(nodes...)
}

// conditions is the statement's Condition as one expression: every
// operator and key must hold, any of a key's values may.
func conditions(s kernel.Statement) ([]ast.Node, error) {
	var out []ast.Node
	ops := make([]string, 0, len(s.Condition))
	for op := range s.Condition {
		ops = append(ops, op)
	}
	slices.Sort(ops) // map order is random; keep the compiled text stable
	for _, opName := range ops {
		q, op, ok := policy.SplitOperator(opName)
		if !ok {
			return nil, fmt.Errorf("%w: unknown operator %q", ErrCompile, opName)
		}
		keys := s.Condition[opName]
		names := make([]string, 0, len(keys))
		for k := range keys {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, name := range names {
			n, err := condition(q, op.Name, name, keys[name])
			if err != nil {
				return nil, err
			}
			out = append(out, n)
		}
	}
	return out, nil
}

func condition(q, op, keyName string, values []string) (ast.Node, error) {
	k, ok := policy.KeyNamed(keyName)
	if !ok || len(values) == 0 {
		return ast.Node{}, fmt.Errorf("%w: condition %s %s", ErrCompile, op, keyName)
	}
	attr := ast.Context().Access(contextNames[strings.ToLower(k.Name)])
	each := func(f func(v string) (ast.Node, error)) ([]ast.Node, error) {
		out := make([]ast.Node, len(values))
		for i, v := range values {
			n, err := f(v)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	}
	if k.Type == policy.KeyMulti {
		switch {
		case q == "ForAnyValue" && op == "StringEquals":
			return attr.ContainsAny(stringSet(values)), nil
		case q == "ForAllValues" && op == "StringEquals":
			return stringSet(values).ContainsAll(attr), nil
		case q == "ForAllValues" && op == "StringNotEquals":
			return ast.Not(attr.ContainsAny(stringSet(values))), nil
		}
		return ast.Node{}, fmt.Errorf("%w: %s:%s on %s", ErrCompile, q, op, k.Name)
	}
	var nodes []ast.Node
	var err error
	switch op {
	case "StringEquals":
		nodes, err = each(func(v string) (ast.Node, error) { return attr.Equal(ast.String(v)), nil })
	case "StringNotEquals":
		nodes, err = each(func(v string) (ast.Node, error) { return attr.NotEqual(ast.String(v)), nil })
		n, _ := and(nodes)
		return n, err
	case "StringLike":
		nodes, err = each(func(v string) (ast.Node, error) { return attr.Like(pattern(v)), nil })
	case "StringNotLike":
		nodes, err = each(func(v string) (ast.Node, error) { return ast.Not(attr.Like(pattern(v))), nil })
		n, _ := and(nodes)
		return n, err
	case "Bool":
		nodes, err = each(func(v string) (ast.Node, error) {
			b, err := strconv.ParseBool(v)
			return attr.Equal(ast.Boolean(b)), err //nolint:wrapcheck // validation names it
		})
	case "DateGreaterThan", "DateLessThan":
		nodes, err = each(func(v string) (ast.Node, error) {
			t, err := policy.ParseDate(v)
			if op == "DateGreaterThan" {
				return attr.GreaterThan(ast.Long(t.UnixMilli())), err //nolint:wrapcheck // validation names it
			}
			return attr.LessThan(ast.Long(t.UnixMilli())), err //nolint:wrapcheck // validation names it
		})
	default:
		return ast.Node{}, fmt.Errorf("%w: unknown operator %q", ErrCompile, op)
	}
	if err != nil {
		return ast.Node{}, err
	}
	return or(nodes), nil
}

// match is the statement's resource and conditions as one expression;
// false when the statement has neither and so always matches.
func match(s kernel.Statement, principalID string) (ast.Node, bool, error) {
	cs, err := conditions(s)
	if err != nil {
		return ast.Node{}, false, err
	}
	if r, ok := resources(s, principalID); ok {
		cs = append([]ast.Node{r}, cs...)
	}
	n, ok := and(cs)
	return n, ok, nil
}

// inTarget is a guardrail target's subtree as a condition on the resource:
// none for the organisation, which holds everything.
func inTarget(target kernel.SRN) (ast.Node, bool) {
	if target == kernel.OrganisationSRN {
		return ast.Node{}, false
	}
	_, _, res, _ := target.Parts()
	srn := ast.Resource().Access("srn")
	base := kernel.SRNPrefix + "*::" + res
	return srn.Like(pattern(base)).Or(srn.Like(pattern(base + "/*"))), true
}

// Compiled is a request's policy set and what each policy came from.
type Compiled struct {
	Set     *cedar.PolicySet
	Reasons map[cedar.PolicyID]kernel.Reason
	// Text is the Cedar source, for the simulator and for reading.
	Text []string
}

func (c *Compiled) add(pol *ast.Policy, r kernel.Reason) {
	id := cedar.PolicyID(fmt.Sprintf("s%d", len(c.Reasons)))
	pol = pol.Annotate("policy", types.String(r.Policy)).Annotate("sid", types.String(r.Sid))
	c.Set.Add(id, cedar.NewPolicyFromAST(pol))
	c.Reasons[id] = r
	c.Text = append(c.Text, string(pol.MarshalCedar()))
}

func reason(p kernel.Policy, i int, s kernel.Statement) kernel.Reason {
	sid := s.Sid
	if sid == "" {
		sid = fmt.Sprintf("Statement%d", i+1)
	}
	return kernel.Reason{PolicySRN: p.SRN, Policy: p.Name, Version: p.Version, Kind: p.Kind, Via: p.Via, Sid: sid, Effect: s.Effect}
}

// Compile is the Cedar policy set deciding action for the principal:
// every statement that names the action, and the ceilings.
func Compile(p kernel.Principal, guardrails []kernel.Policy, action kernel.Action) (*Compiled, error) {
	c := &Compiled{Set: cedar.NewPolicySet(), Reasons: map[cedar.PolicyID]kernel.Reason{}}
	self := principalUID(p)
	var boundaries []kernel.Policy
	for _, pol := range p.Policies {
		if pol.Kind == kernel.KindBoundary {
			boundaries = append(boundaries, pol)
			continue
		}
		for i, s := range pol.Document.Statement {
			actions := policy.StatementActions(s)
			if !slices.Contains(actions, action) {
				continue
			}
			uids := make([]types.EntityUID, len(actions))
			for j, a := range actions {
				uids[j] = actionUID(a)
			}
			var cp *ast.Policy
			if s.Effect == kernel.Deny {
				cp = ast.Forbid()
			} else {
				cp = ast.Permit()
			}
			cp = cp.PrincipalEq(self).ActionInSet(uids...)
			m, ok, err := match(s, p.ID)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", pol.Name, reason(pol, i, s).Sid, err)
			}
			if ok {
				cp = cp.When(m)
			}
			c.add(cp, reason(pol, i, s))
		}
	}
	for _, b := range boundaries {
		if err := c.ceiling(p, []kernel.Policy{b}, action, ast.Node{}, false); err != nil {
			return nil, err
		}
	}
	// Guardrails apply level by level, as service control policies do at
	// each organisational unit on the path: every level with guardrails
	// must allow the request.
	var targets []kernel.SRN
	for _, g := range guardrails {
		if !slices.Contains(targets, g.Target) {
			targets = append(targets, g.Target)
		}
	}
	for _, t := range targets {
		var level []kernel.Policy
		for _, g := range guardrails {
			if g.Target == t {
				level = append(level, g)
			}
		}
		in, scoped := inTarget(t)
		if err := c.ceiling(p, level, action, in, scoped); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// ceiling compiles a boundary or one guardrail level: its Deny statements
// as forbids, and one forbid unless any of its Allows matches.
func (c *Compiled) ceiling(p kernel.Principal, ps []kernel.Policy, action kernel.Action, in ast.Node, scoped bool) error {
	var allows []ast.Node
	always := false
	first := kernel.Reason{}
	for pi, pol := range ps {
		for i, s := range pol.Document.Statement {
			if pi == 0 && i == 0 {
				first = reason(pol, i, s)
			}
			if !slices.Contains(policy.StatementActions(s), action) {
				continue
			}
			m, ok, err := match(s, p.ID)
			if err != nil {
				return fmt.Errorf("%s %s: %w", pol.Name, reason(pol, i, s).Sid, err)
			}
			if s.Effect == kernel.Deny {
				f := ast.Forbid().ActionEq(actionUID(action))
				conds := []ast.Node{}
				if scoped {
					conds = append(conds, in)
				}
				if ok {
					conds = append(conds, m)
				}
				if n, any := and(conds); any {
					f = f.When(n)
				}
				c.add(f, reason(pol, i, s))
				continue
			}
			if !ok {
				always = true
			} else {
				allows = append(allows, m)
			}
		}
	}
	if always {
		return nil
	}
	f := ast.Forbid().ActionEq(actionUID(action))
	if scoped {
		f = f.When(in)
	}
	if len(allows) > 0 {
		f = f.Unless(or(allows))
	}
	r := first
	names := make([]string, len(ps))
	for i, pol := range ps {
		names[i] = pol.Name
	}
	r.Policy, r.Sid, r.Effect, r.Ceiling = strings.Join(names, ", "), "NotAllowed", kernel.Deny, true
	if len(ps) > 1 {
		r.PolicySRN, r.Version = ps[0].Target, ""
	}
	c.add(f, r)
	return nil
}

// Context is the request's context record, the condition keys' values.
func Context(p kernel.Principal, now time.Time, secure bool) types.Record {
	groups := make([]types.Value, len(p.Groups))
	for i, g := range p.Groups {
		groups[i] = types.String(g)
	}
	method := string(p.Via)
	if method == "" {
		method = string(kernel.ViaAnonymous)
	}
	return types.NewRecord(types.RecordMap{
		"now":             types.Long(now.UnixMilli()),
		"principalType":   types.String(p.Kind),
		"authMethod":      types.String(method),
		"principalSrn":    types.String(p.SRN()),
		"principalGroups": types.NewSet(groups...),
		"secureTransport": types.Boolean(secure),
	})
}

// Decide answers one request.
func Decide(r Request) (kernel.Decision, error) {
	c, err := Compile(r.Principal, r.Guardrails, r.Action)
	if err != nil {
		return kernel.Decision{Outcome: kernel.ImplicitDeny, Reasons: []kernel.Reason{}}, fmt.Errorf("%w: %w", ErrEvaluation, err)
	}
	return c.Decide(r)
}

// Decide answers r with an already compiled set.
func (c *Compiled) Decide(r Request) (kernel.Decision, error) {
	res := resourceUID(r.Resource)
	entities := cedar.EntityMap{
		principalUID(r.Principal): types.Entity{UID: principalUID(r.Principal)},
		res:                       types.Entity{UID: res, Attributes: types.NewRecord(types.RecordMap{"srn": types.String(r.Resource)})},
	}
	ok, diag := cedar.Authorize(c.Set, entities, cedar.Request{
		Principal: principalUID(r.Principal), Action: actionUID(r.Action), Resource: res,
		Context: Context(r.Principal, r.Now, r.Secure),
	})
	d := kernel.Decision{Outcome: kernel.ImplicitDeny, Reasons: []kernel.Reason{}}
	if len(diag.Errors) > 0 {
		return d, fmt.Errorf("%w: %s", ErrEvaluation, diag.Errors[0].Message)
	}
	explicit := false
	for _, rs := range diag.Reasons {
		why := c.Reasons[rs.PolicyID]
		d.Reasons = append(d.Reasons, why)
		if why.Effect == kernel.Deny && !why.Ceiling {
			explicit = true
		}
	}
	switch {
	case ok == cedar.Allow:
		d.Outcome = kernel.Allowed
	case explicit:
		d.Outcome = kernel.ExplicitDeny
	}
	slices.SortFunc(d.Reasons, func(a, b kernel.Reason) int {
		return strings.Compare(a.Policy+a.Sid, b.Policy+b.Sid)
	})
	return d, nil
}

// Schema is the Cedar schema the compiled policies are written against,
// generated from the action catalogue.
func Schema() string {
	var b strings.Builder
	b.WriteString("// Generated from internal/kernel/actions.go by UPDATE_CEDAR_SCHEMA=1 go test ./internal/identity/authz; do not edit.\n\n")
	b.WriteString("entity User;\nentity Application;\nentity Anonymous;\n\n")
	b.WriteString("// Every resource, named by its SRN.\nentity Resource {\n  srn: String,\n};\n\n")
	b.WriteString("// The condition keys: sw:CurrentTime is now (Unix milliseconds), and so on.\n")
	b.WriteString("type RequestContext = {\n  now: Long,\n  principalType: String,\n  authMethod: String,\n" +
		"  principalSrn: String,\n  principalGroups: Set<String>,\n  secureTransport: Bool,\n};\n")
	for _, svc := range kernel.Services() {
		fmt.Fprintf(&b, "\n// %s\n", svc)
		for _, d := range kernel.Catalogue {
			if d.Action.Service() == svc {
				fmt.Fprintf(&b, "action %q appliesTo {\n  principal: [User, Application, Anonymous],\n"+
					"  resource: [Resource],\n  context: RequestContext,\n};\n", string(d.Action))
			}
		}
	}
	return b.String()
}
