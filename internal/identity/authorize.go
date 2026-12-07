package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// PlaceSource reads the place tree SRNs are made from.
type PlaceSource func(ctx context.Context) (kernel.PlaceTree, error)

// UsePlaces sets where the place tree comes from. Without it every place
// is taken to be directly under the organisation and every plan on no
// floor, so only "*" and organisation-wide resources match.
func (m *Module) UsePlaces(p PlaceSource) { m.places = p }

// Places is the place tree.
func (m *Module) Places(ctx context.Context) (kernel.PlaceTree, error) {
	if m.places == nil {
		return kernel.PlaceTree{}, nil
	}
	return m.places(ctx)
}

// documents are what policy ids resolve to: Spaceweave-managed policies
// from code, customer-managed ones at their default version.
type documents struct {
	customer map[string]store.VersionRecord
	kinds    map[string]kernel.PolicyKind
}

func (m *Module) documents(ctx context.Context) (documents, error) {
	vs, err := m.st.DefaultDocuments(ctx)
	if err != nil {
		return documents{}, err //nolint:wrapcheck // the store names it
	}
	ps, err := m.st.Policies(ctx)
	if err != nil {
		return documents{}, err //nolint:wrapcheck // the store names it
	}
	d := documents{customer: vs, kinds: map[string]kernel.PolicyKind{}}
	for _, p := range ps {
		d.kinds[p.ID] = p.Kind
	}
	return d, nil
}

// policy is the managed policy id as kind, held via via. A policy whose
// stored document no longer parses is skipped with ok false: it was valid
// when saved, so this means the grammar changed under it.
func (d documents) policy(id string, kind kernel.PolicyKind, via string) (kernel.Policy, bool) {
	if m, ok := policy.ManagedNamed(id); ok {
		return m.Policy(kind, via), true
	}
	v, ok := d.customer[id]
	if !ok {
		return kernel.Policy{}, false
	}
	doc, err := kernel.ParseDocument(v.Document)
	if err != nil {
		return kernel.Policy{}, false
	}
	return kernel.Policy{
		SRN: customerSRN(id), Name: id, Version: "v" + strconv.Itoa(v.Version), Kind: kind, Via: via, Document: doc,
	}, true
}

func customerSRN(id string) kernel.SRN { return kernel.IdentitySRN(kernel.ResPolicy, id) }

func inline(holder api.PrincipalRef, name, text, via string) (kernel.Policy, bool) {
	doc, err := kernel.ParseDocument(text)
	return kernel.Policy{SRN: holder.SRN(), Name: name, Kind: kernel.KindIdentity, Via: via, Document: doc}, err == nil
}

// heldPolicies are every identity policy and the boundary of a principal
// in groups, with legacy capabilities (a group's, or an application
// token's) as an inline policy named Capabilities.
func (m *Module) heldPolicies(ctx context.Context, self api.PrincipalRef, groups []string, selfCaps []api.Capability) ([]kernel.Policy, error) {
	docs, err := m.documents(ctx)
	if err != nil {
		return nil, err
	}
	custom, err := m.st.Roles(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	refs := []api.PrincipalRef{}
	if self.ID != "" {
		refs = append(refs, self)
	}
	for _, g := range groups {
		refs = append(refs, api.PrincipalRef{Type: api.PrincipalGroup, ID: g})
	}
	out := []kernel.Policy{}
	for _, g := range groups {
		via := "group:" + g
		for _, mp := range policy.BuiltInGroupPolicies(g) {
			out = append(out, mp.Policy(kernel.KindIdentity, via))
		}
		if i := slices.IndexFunc(custom, func(r api.Role) bool { return r.ID == g }); i >= 0 && len(custom[i].Capabilities) > 0 {
			out = append(out, capabilityPolicy(api.PrincipalRef{Type: api.PrincipalGroup, ID: g}, custom[i].Capabilities, via+":inline"))
		}
	}
	if len(selfCaps) > 0 {
		out = append(out, capabilityPolicy(self, selfCaps, "inline"))
	}
	if len(refs) == 0 {
		return out, nil
	}
	atts, err := m.st.Attachments(ctx, refs...)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, a := range atts {
		if p, ok := docs.policy(a.PolicyID, kernel.KindIdentity, viaOf(self, a.Principal, "attached")); ok {
			out = append(out, p)
		}
	}
	ins, err := m.st.Inline(ctx, refs...)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, r := range ins {
		if p, ok := inline(r.Principal, r.Name, r.Document, viaOf(self, r.Principal, "inline")); ok {
			out = append(out, p)
		}
	}
	if self.Type != api.PrincipalGroup && self.ID != "" {
		bs, err := m.st.Boundaries(ctx, self)
		if err != nil {
			return nil, err //nolint:wrapcheck // the store names it
		}
		for _, b := range bs {
			if p, ok := docs.policy(b.PolicyID, kernel.KindBoundary, "boundary"); ok {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func viaOf(self, holder api.PrincipalRef, direct string) string {
	if holder == self {
		return direct
	}
	if direct == "inline" {
		return "group:" + holder.ID + ":inline"
	}
	return "group:" + holder.ID
}

func capabilityPolicy(holder api.PrincipalRef, cs []api.Capability, via string) kernel.Policy {
	return kernel.Policy{SRN: holder.SRN(), Name: "Capabilities", Kind: kernel.KindIdentity, Via: via, Document: kernel.CapabilityDocument(cs)}
}

// withPolicies fills the coarse summaries from p's policies.
func withPolicies(p api.Principal, ps []kernel.Policy, groups []string) api.Principal {
	p.Policies, p.Groups = ps, groups
	p.Actions = policy.Coarse(ps)
	p.Capabilities = policy.CapabilitiesOf(p.Actions)
	return p
}

// guardrails are every attached guardrail as a decision uses it.
func (m *Module) guardrails(ctx context.Context) ([]kernel.Policy, error) {
	gs, err := m.st.Guardrails(ctx)
	if err != nil || len(gs) == 0 {
		return []kernel.Policy{}, err //nolint:wrapcheck // the store names it
	}
	docs, err := m.documents(ctx)
	if err != nil {
		return nil, err
	}
	out := []kernel.Policy{}
	for _, g := range gs {
		if p, ok := docs.policy(g.PolicyID, kernel.KindGuardrail, "guardrail"); ok {
			p.Target = g.Target
			out = append(out, p)
		}
	}
	return out, nil
}

// Authorize decides whether the context's principal may take action on
// resource. A request is allowed only by an identity policy, and never
// past an explicit deny, the principal's boundary or a guardrail.
func (m *Module) Authorize(ctx context.Context, action kernel.Action, resource kernel.SRN) (kernel.Decision, error) {
	return m.Authorizer(ctx).Authorize(ctx, action, resource) //nolint:wrapcheck // the authorizer names it
}

// Authorizer is an authorizer for one request: it reads the guardrails and
// the place tree once, however many items a list asks about.
func (m *Module) Authorizer(ctx context.Context) kernel.Authorizer {
	return &requestAuthorizer{m: m, secure: api.SecureFrom(ctx)}
}

type requestAuthorizer struct {
	m      *Module
	secure bool

	once       sync.Once
	guardrails []kernel.Policy
	err        error

	treeOnce sync.Once
	tree     kernel.PlaceTree
	treeErr  error
}

func (r *requestAuthorizer) Places(ctx context.Context) (kernel.PlaceTree, error) {
	r.treeOnce.Do(func() { r.tree, r.treeErr = r.m.Places(ctx) })
	return r.tree, r.treeErr
}

func (r *requestAuthorizer) Authorize(ctx context.Context, action kernel.Action, resource kernel.SRN) (kernel.Decision, error) {
	deny := kernel.Decision{Outcome: kernel.ImplicitDeny, Reasons: []kernel.Reason{}}
	p, ok := api.PrincipalFrom(ctx)
	if !ok {
		return deny, nil
	}
	r.once.Do(func() { r.guardrails, r.err = r.m.guardrails(ctx) })
	if r.err != nil {
		return deny, r.err
	}
	d, err := authz.Decide(authz.Request{
		Principal: p, Guardrails: r.guardrails, Action: action, Resource: resource, Now: r.m.clock(), Secure: r.secure,
	})
	if err != nil {
		r.m.log.Error("authorization failed; denying", "action", action, "resource", resource, "err", err)
		return deny, err //nolint:wrapcheck // authz names it
	}
	if d.Allowed() {
		r.m.touchAccess(ctx, p, action)
	}
	return d, nil
}

// touchEvery is how stale a last-accessed time may be before it is
// written again, so a list of fifty plans writes once, not fifty times.
const touchEvery = time.Minute

func (m *Module) touchAccess(ctx context.Context, p api.Principal, action kernel.Action) {
	ref, ok := refOf(p)
	if !ok {
		return
	}
	key := string(ref.Type) + "/" + ref.ID + "/" + string(action)
	now := m.clock()
	m.accessMu.Lock()
	last, seen := m.accessed[key]
	if seen && now.Sub(last) < touchEvery {
		m.accessMu.Unlock()
		return
	}
	m.accessed[key] = now
	m.accessMu.Unlock()
	if err := m.st.TouchAccess(ctx, ref, action, now); err != nil {
		m.log.Warn("access not recorded", "err", err)
	}
}

func refOf(p api.Principal) (api.PrincipalRef, bool) {
	switch p.Kind {
	case api.KindUser:
		return api.PrincipalRef{Type: api.PrincipalUser, ID: p.ID}, true
	case api.KindApplication:
		return api.PrincipalRef{Type: api.PrincipalToken, ID: p.ID}, true
	}
	return api.PrincipalRef{}, false
}

// must is the context's principal if it may take action on resource:
// ErrUnauthenticated for nobody, ErrForbidden naming the action otherwise.
func (m *Module) must(ctx context.Context, action kernel.Action, resource kernel.SRN) (api.Principal, error) {
	p, ok := api.PrincipalFrom(ctx)
	if !ok {
		return p, api.ErrUnauthenticated
	}
	d, err := m.Authorize(ctx, action, resource)
	switch {
	case err != nil:
		return p, fmt.Errorf("%w: %s could not be decided", api.ErrForbidden, action)
	case d.Allowed():
		return p, nil
	case p.Kind == api.KindAnonymous:
		return p, api.ErrUnauthenticated
	}
	return p, fmt.Errorf("%w: %s on %s (%s)", api.ErrForbidden, action, resource, d.Outcome)
}

// Allowed is which of actions the caller may take on resource.
func (m *Module) Allowed(ctx context.Context, resource kernel.SRN, actions []kernel.Action) ([]kernel.Action, error) {
	az := m.Authorizer(ctx)
	out := []kernel.Action{}
	for _, a := range actions {
		d, err := az.Authorize(ctx, a, resource)
		if err != nil && !errors.Is(err, authz.ErrEvaluation) {
			return nil, err //nolint:wrapcheck // the store names it
		}
		if d.Allowed() {
			out = append(out, a)
		}
	}
	return out, nil
}
