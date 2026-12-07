package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func policySRN(id string) kernel.SRN {
	if _, ok := policy.ManagedNamed(id); ok {
		return kernel.ManagedPolicySRN(id)
	}
	return customerSRN(id)
}

// policyName is IAM's: letters, digits and +=,.@_- up to 128.
var policyName = regexp.MustCompile(`^[A-Za-z0-9+=,.@_-]{1,128}$`)

func findings(fs []policy.Finding) []api.Finding {
	out := make([]api.Finding, len(fs))
	for i, f := range fs {
		out[i] = api.Finding{Severity: string(f.Severity), Code: f.Code, Message: f.Message, Statement: f.Statement, Sid: f.Sid}
	}
	return out
}

// checkDocument refuses a document validation finds errors in, naming
// each, as IAM refuses a policy Access Analyzer would flag as an error.
func checkDocument(text string, kind kernel.PolicyKind) error {
	_, fs := policy.Validate(text, kind)
	var problems []string
	for _, f := range fs {
		if f.Severity == policy.SevError {
			where := ""
			if f.Statement > 0 {
				where = fmt.Sprintf("statement %d: ", f.Statement)
			}
			problems = append(problems, where+f.Message)
		}
	}
	return invalid(problems)
}

func (m *Module) counts(ctx context.Context) (map[string]int, error) {
	n := map[string]int{}
	atts, err := m.st.Attachments(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, a := range atts {
		n[a.PolicyID]++
	}
	bs, err := m.st.Boundaries(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, b := range bs {
		n[b.PolicyID]++
	}
	gs, err := m.st.Guardrails(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, g := range gs {
		n[g.PolicyID]++
	}
	for g := range strings.FieldsSeq("administrator editor viewer") {
		for _, mp := range policy.BuiltInGroupPolicies(g) {
			n[mp.Name]++
		}
	}
	return n, nil
}

func managedOut(mp policy.Managed, n int) api.ManagedPolicy {
	text, _ := jsonIndent(mp.Document)
	return api.ManagedPolicy{
		ID: mp.Name, SRN: mp.SRN(), Name: mp.Name, Description: mp.Description, Type: api.PolicySpaceweave,
		Kind: mp.Kind, DefaultVersion: "v1", Document: text, AttachmentCount: n,
	}
}

func customerOut(p store.PolicyRecord, doc string, n int) api.ManagedPolicy {
	return api.ManagedPolicy{
		ID: p.ID, SRN: customerSRN(p.ID), Name: p.ID, Description: p.Description, Type: api.PolicyCustomer, Kind: p.Kind,
		DefaultVersion: "v" + strconv.Itoa(p.DefaultVersion), Document: doc, AttachmentCount: n,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// Policies lists managed policies: Spaceweave's first, then the
// customer's, by name.
func (m *Module) Policies(ctx context.Context, q api.PolicyQuery) ([]api.ManagedPolicy, error) {
	if _, err := m.must(ctx, kernel.ListPolicies, customerSRN("*")); err != nil {
		return nil, err
	}
	n, err := m.counts(ctx)
	if err != nil {
		return nil, err
	}
	out := []api.ManagedPolicy{}
	if q.Type != api.PolicyCustomer {
		for _, mp := range policy.ManagedPolicies {
			out = append(out, managedOut(mp, n[mp.Name]))
		}
	}
	if q.Type != api.PolicySpaceweave {
		ps, err := m.st.Policies(ctx)
		if err != nil {
			return nil, err //nolint:wrapcheck // the store names it
		}
		docs, err := m.st.DefaultDocuments(ctx)
		if err != nil {
			return nil, err //nolint:wrapcheck // the store names it
		}
		for _, p := range ps {
			out = append(out, customerOut(p, docs[p.ID].Document, n[p.ID]))
		}
	}
	if q.Kind != "" {
		out = slices.DeleteFunc(out, func(p api.ManagedPolicy) bool { return p.Kind != q.Kind })
	}
	return out, nil
}

func (m *Module) policy(ctx context.Context, id string) (api.ManagedPolicy, error) {
	n, err := m.counts(ctx)
	if err != nil {
		return api.ManagedPolicy{}, err
	}
	if mp, ok := policy.ManagedNamed(id); ok {
		return managedOut(mp, n[id]), nil
	}
	p, err := m.st.Policy(ctx, id)
	if err != nil {
		return api.ManagedPolicy{}, err //nolint:wrapcheck // the store names it
	}
	docs, err := m.st.DefaultDocuments(ctx)
	return customerOut(p, docs[id].Document, n[id]), err //nolint:wrapcheck // the store names it
}

// Policy is one managed policy with its default document.
func (m *Module) Policy(ctx context.Context, id string) (api.ManagedPolicy, error) {
	if _, err := m.must(ctx, kernel.GetPolicy, policySRN(id)); err != nil {
		return api.ManagedPolicy{}, err
	}
	return m.policy(ctx, id)
}

// CreatePolicy writes a customer-managed policy at version v1.
func (m *Module) CreatePolicy(ctx context.Context, in api.PolicyInput) (api.ManagedPolicy, error) {
	p, err := m.must(ctx, kernel.CreatePolicy, customerSRN(in.Name))
	if err != nil {
		return api.ManagedPolicy{}, err
	}
	if in.Kind == "" {
		in.Kind = kernel.KindIdentity
	}
	var problems []string
	if !policyName.MatchString(in.Name) {
		problems = append(problems, "a policy's name is 1 to 128 letters, digits and +=,.@_-")
	}
	if _, ok := policy.ManagedNamed(in.Name); ok {
		problems = append(problems, in.Name+" is a Spaceweave-managed policy's name")
	}
	if in.Kind != kernel.KindIdentity && in.Kind != kernel.KindGuardrail {
		problems = append(problems, "kind must be identity or guardrail")
	}
	if len(in.Description) > 1000 {
		problems = append(problems, "a description is at most 1000 characters")
	}
	if err := invalid(problems); err != nil {
		return api.ManagedPolicy{}, err
	}
	if err := checkDocument(in.Document, in.Kind); err != nil {
		return api.ManagedPolicy{}, err
	}
	now := m.clock()
	rec := store.PolicyRecord{ID: in.Name, Description: in.Description, Kind: in.Kind, CreatedBy: p.Actor(), CreatedAt: now}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreatePolicy(ctx, rec, in.Document); err != nil {
			if errors.Is(err, api.ErrConflict) {
				return &api.ConflictError{Kind: api.ErrConflict, Detail: "a policy named " + in.Name + " already exists"}
			}
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventPolicyCreated.Draft(customerSRN(in.Name), api.PolicyEvent{Policy: in.Name, Kind: in.Kind}))
	})
	if err != nil {
		return api.ManagedPolicy{}, err //nolint:wrapcheck // from the transaction's steps
	}
	return m.policy(ctx, in.Name)
}

func (m *Module) customer(ctx context.Context, id string) (store.PolicyRecord, error) {
	if _, ok := policy.ManagedNamed(id); ok {
		return store.PolicyRecord{}, &api.ConflictError{
			Kind:   api.ErrConflict,
			Detail: id + " is managed by Spaceweave and can't be changed",
		}
	}
	p, err := m.st.Policy(ctx, id)
	return p, err //nolint:wrapcheck // the store names it
}

// DeletePolicy deletes a customer-managed policy that nothing uses, as IAM
// refuses to delete a policy still attached.
func (m *Module) DeletePolicy(ctx context.Context, id string) error {
	_, err := m.must(ctx, kernel.DeletePolicy, policySRN(id))
	if err != nil {
		return err
	}
	if _, err := m.customer(ctx, id); err != nil {
		return err
	}
	n, err := m.counts(ctx)
	if err != nil {
		return err
	}
	if n[id] > 0 {
		return &api.ConflictError{Kind: api.ErrConflict, Detail: fmt.Sprintf("%s is attached to %d entities; detach it first", id, n[id])}
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		if err := m.st.DeletePolicy(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventPolicyDeleted.Draft(customerSRN(id), api.PolicyEvent{Policy: id}))
	})
}

func versionOut(v store.VersionRecord, def int) api.PolicyVersion {
	return api.PolicyVersion{
		Version: "v" + strconv.Itoa(v.Version), IsDefault: v.Version == def, Document: v.Document,
		CreatedAt: v.CreatedAt, CreatedBy: v.CreatedBy,
	}
}

// PolicyVersions are a policy's versions, newest first.
func (m *Module) PolicyVersions(ctx context.Context, id string) ([]api.PolicyVersion, error) {
	if _, err := m.must(ctx, kernel.GetPolicyVersion, policySRN(id)); err != nil {
		return nil, err
	}
	if mp, ok := policy.ManagedNamed(id); ok {
		text, _ := jsonIndent(mp.Document)
		return []api.PolicyVersion{{Version: "v1", IsDefault: true, Document: text, CreatedBy: "spaceweave"}}, nil
	}
	p, err := m.st.Policy(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	vs, err := m.st.Versions(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := make([]api.PolicyVersion, len(vs))
	for i, v := range vs {
		out[i] = versionOut(v, p.DefaultVersion)
	}
	return out, nil
}

func parseVersion(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "v"))
	if err != nil || !strings.HasPrefix(s, "v") || n < 1 {
		return 0, api.ErrNotFound
	}
	return n, nil
}

// PolicyVersion is one version.
func (m *Module) PolicyVersion(ctx context.Context, id, version string) (api.PolicyVersion, error) {
	vs, err := m.PolicyVersions(ctx, id)
	if err != nil {
		return api.PolicyVersion{}, err
	}
	i := slices.IndexFunc(vs, func(v api.PolicyVersion) bool { return v.Version == version })
	if i < 0 {
		return api.PolicyVersion{}, api.ErrNotFound
	}
	return vs[i], nil
}

// CreatePolicyVersion adds a version; with five already, IAM refuses until
// one is deleted, and so does this.
func (m *Module) CreatePolicyVersion(ctx context.Context, id, document string, setDefault bool) (api.PolicyVersion, error) {
	who, err := m.must(ctx, kernel.CreatePolicyVersion, policySRN(id))
	if err != nil {
		return api.PolicyVersion{}, err
	}
	var out api.PolicyVersion
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		p, err := m.customer(ctx, id)
		if err != nil {
			return err
		}
		if err := checkDocument(document, p.Kind); err != nil {
			return err
		}
		vs, err := m.st.Versions(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if len(vs) >= api.MaxPolicyVersions {
			return &api.ConflictError{Kind: api.ErrConflict, Detail: fmt.Sprintf("%s has %d versions, the most a policy keeps; delete one first", id, api.MaxPolicyVersions)}
		}
		v := store.VersionRecord{PolicyID: id, Document: document, CreatedBy: who.Actor(), CreatedAt: m.clock()}
		if err := m.st.AddVersion(ctx, p, v, setDefault); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		v.Version = p.NextVersion
		def := p.DefaultVersion
		if setDefault {
			def = v.Version
		}
		out = versionOut(v, def)
		return m.publish(ctx, api.EventPolicyVersionCreated.Draft(customerSRN(id),
			api.PolicyVersionEvent{Policy: id, Version: out.Version, Default: setDefault}))
	})
	return out, err //nolint:wrapcheck // from the transaction's steps
}

// DeletePolicyVersion deletes a version other than the default.
func (m *Module) DeletePolicyVersion(ctx context.Context, id, version string) error {
	_, err := m.must(ctx, kernel.DeletePolicyVersion, policySRN(id))
	if err != nil {
		return err
	}
	n, err := parseVersion(version)
	if err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		p, err := m.customer(ctx, id)
		if err != nil {
			return err
		}
		if n == p.DefaultVersion {
			return &api.ConflictError{Kind: api.ErrConflict, Detail: version + " is the default version; make another the default first"}
		}
		if err := m.st.DeleteVersion(ctx, id, n, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventPolicyVersionDeleted.Draft(customerSRN(id), api.PolicyVersionEvent{Policy: id, Version: version}))
	})
}

// SetDefaultPolicyVersion puts a version in force: also how a policy is
// rolled back.
func (m *Module) SetDefaultPolicyVersion(ctx context.Context, id, version string) (api.ManagedPolicy, error) {
	_, err := m.must(ctx, kernel.SetDefaultPolicyVer, policySRN(id))
	if err != nil {
		return api.ManagedPolicy{}, err
	}
	n, err := parseVersion(version)
	if err != nil {
		return api.ManagedPolicy{}, err
	}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		p, err := m.customer(ctx, id)
		if err != nil {
			return err
		}
		vs, err := m.st.Versions(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if !slices.ContainsFunc(vs, func(v store.VersionRecord) bool { return v.Version == n }) {
			return api.ErrNotFound
		}
		if err := m.st.SetDefault(ctx, id, n, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		d := api.DefaultVersionSet{Policy: id, Version: version}
		d.Previous.Version = "v" + strconv.Itoa(p.DefaultVersion)
		return m.publish(ctx, api.EventDefaultVersionSet.Draft(customerSRN(id), d))
	})
	if err != nil {
		return api.ManagedPolicy{}, err //nolint:wrapcheck // from the transaction's steps
	}
	return m.policy(ctx, id)
}

// PolicyEntities are what a policy is attached to.
func (m *Module) PolicyEntities(ctx context.Context, id string) ([]api.PolicyEntity, error) {
	if _, err := m.must(ctx, kernel.ListEntitiesForPolicy, policySRN(id)); err != nil {
		return nil, err
	}
	if _, err := m.policy(ctx, id); err != nil {
		return nil, err
	}
	out := []api.PolicyEntity{}
	for g := range strings.FieldsSeq("administrator editor viewer") {
		if slices.ContainsFunc(policy.BuiltInGroupPolicies(g), func(mp policy.Managed) bool { return mp.Name == id }) {
			out = append(out, api.PolicyEntity{Principal: &api.PrincipalRef{Type: api.PrincipalGroup, ID: g}, Name: g, As: "permissions"})
		}
	}
	add := func(as string, recs []store.Attachment, err error) error {
		if err != nil {
			return err
		}
		for _, a := range recs {
			if a.PolicyID == id {
				ref := a.Principal
				out = append(out, api.PolicyEntity{Principal: &ref, Name: m.nameOf(ctx, ref), As: as})
			}
		}
		return nil
	}
	atts, err := m.st.Attachments(ctx)
	if err := add("permissions", atts, err); err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	bs, err := m.st.Boundaries(ctx)
	if err := add("boundary", bs, err); err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	gs, err := m.st.Guardrails(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, g := range gs {
		if g.PolicyID == id {
			out = append(out, api.PolicyEntity{Target: g.Target, Name: m.targetName(ctx, g.Target), As: "guardrail"})
		}
	}
	return out, nil
}

// nameOf is a principal's display name, or its id when it is gone.
func (m *Module) nameOf(ctx context.Context, ref api.PrincipalRef) string {
	switch ref.Type {
	case api.PrincipalUser:
		if u, err := m.st.UserByID(ctx, ref.ID); err == nil {
			return u.Name
		}
	case api.PrincipalGroup:
		if roles, err := m.roles(ctx); err == nil {
			if i := slices.IndexFunc(roles, func(r api.Role) bool { return r.ID == ref.ID }); i >= 0 {
				return roles[i].Name
			}
		}
	case api.PrincipalToken:
		if ts, err := m.st.Tokens(ctx, api.TokenApplication, ""); err == nil {
			if i := slices.IndexFunc(ts, func(t api.Token) bool { return t.ID == ref.ID }); i >= 0 {
				return ts[i].Name
			}
		}
	}
	return ref.ID
}

// ValidatePolicy checks a document, as Access Analyzer's ValidatePolicy.
func (m *Module) ValidatePolicy(ctx context.Context, document string, kind kernel.PolicyKind) ([]api.Finding, error) {
	if _, err := m.must(ctx, kernel.ValidatePolicy, customerSRN("*")); err != nil {
		return nil, err
	}
	if kind == "" {
		kind = kernel.KindIdentity
	}
	_, fs := policy.Validate(document, kind)
	return findings(fs), nil
}

// exists checks a principal is there to hold policies.
func (m *Module) exists(ctx context.Context, ref api.PrincipalRef) error {
	switch ref.Type {
	case api.PrincipalUser:
		_, err := m.st.UserByID(ctx, ref.ID)
		return err //nolint:wrapcheck // the store names it
	case api.PrincipalGroup:
		roles, err := m.roles(ctx)
		if err == nil && !slices.ContainsFunc(roles, func(r api.Role) bool { return r.ID == ref.ID }) {
			err = api.ErrNotFound
		}
		return err
	case api.PrincipalToken:
		ts, err := m.st.Tokens(ctx, api.TokenApplication, "")
		if err == nil && !slices.ContainsFunc(ts, func(t api.Token) bool { return t.ID == ref.ID }) {
			err = api.ErrNotFound
		}
		return err //nolint:wrapcheck // the store names it
	}
	return api.ErrNotFound
}

// Permissions are everything that decides what a principal may do.
func (m *Module) Permissions(ctx context.Context, ref api.PrincipalRef) (api.Permissions, error) {
	if _, err := m.must(ctx, kernel.GetPrincipalPolicies, ref.SRN()); err != nil {
		return api.Permissions{}, err
	}
	if err := m.exists(ctx, ref); err != nil {
		return api.Permissions{}, err
	}
	groups := []string{}
	if ref.Type == api.PrincipalUser {
		g, err := m.st.RolesOf(ctx, ref.ID)
		if err != nil {
			return api.Permissions{}, err //nolint:wrapcheck // the store names it
		}
		groups = g
	}
	self := ref
	if ref.Type == api.PrincipalGroup {
		groups, self = []string{ref.ID}, api.PrincipalRef{}
	}
	ps, err := m.heldPolicies(ctx, self, groups)
	if err != nil {
		return api.Permissions{}, err
	}
	out := api.Permissions{
		Principal: ref, SRN: ref.SRN(), Name: m.nameOf(ctx, ref), Groups: groups,
		Attached: []api.AttachedPolicy{}, Inline: []api.InlinePolicy{}, Actions: policy.Coarse(ps),
	}
	inlines, err := m.st.Inline(ctx, append([]api.PrincipalRef{ref}, groupRefs(groups)...)...)
	if err != nil {
		return api.Permissions{}, err //nolint:wrapcheck // the store names it
	}
	for _, p := range ps {
		via := strings.TrimSuffix(p.Via, ":inline")
		if ref.Type == api.PrincipalGroup && via == "group:"+ref.ID || via == "attached" || via == "inline" {
			via = "direct"
		}
		isInline := p.Via == "inline" || strings.HasSuffix(p.Via, ":inline")
		switch {
		case p.Kind == kernel.KindBoundary:
			out.Boundary = &api.AttachedPolicy{ID: p.Name, SRN: p.SRN, Name: p.Name, Type: typeOf(p.Name), Via: "direct"}
		case isInline:
			text, _ := jsonIndent(p.Document)
			in := api.InlinePolicy{Name: p.Name, Document: text, Via: via}
			for _, r := range inlines {
				if r.Name == p.Name && r.Principal.SRN() == p.SRN {
					in.Document, in.UpdatedAt = r.Document, r.UpdatedAt
				}
			}
			out.Inline = append(out.Inline, in)
		default:
			fixed := strings.HasPrefix(p.Via, "group:") && len(policy.BuiltInGroupPolicies(strings.TrimPrefix(p.Via, "group:"))) > 0
			out.Attached = append(out.Attached, api.AttachedPolicy{
				ID: p.Name, SRN: p.SRN, Name: p.Name, Type: typeOf(p.Name), Via: via, Fixed: fixed,
			})
		}
	}
	return out, nil
}

func groupRefs(groups []string) []api.PrincipalRef {
	out := make([]api.PrincipalRef, len(groups))
	for i, g := range groups {
		out[i] = api.PrincipalRef{Type: api.PrincipalGroup, ID: g}
	}
	return out
}

func typeOf(id string) api.PolicyType {
	if _, ok := policy.ManagedNamed(id); ok {
		return api.PolicySpaceweave
	}
	return api.PolicyCustomer
}

// attachable is a managed identity policy that exists.
func (m *Module) attachable(ctx context.Context, id string, want kernel.PolicyKind) error {
	var kind kernel.PolicyKind
	if mp, ok := policy.ManagedNamed(id); ok {
		kind = mp.Kind
	} else {
		p, err := m.st.Policy(ctx, id)
		if errors.Is(err, api.ErrNotFound) {
			return invalid([]string{"there is no policy " + id})
		}
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		kind = p.Kind
	}
	if kind != want {
		return invalid([]string{fmt.Sprintf("%s is a %s policy; this needs an identity policy", id, kind)})
	}
	return nil
}

func (m *Module) changePrincipal(ctx context.Context, action kernel.Action, ref api.PrincipalRef,
	event kernel.EventDef[api.PrincipalPolicy], data api.PrincipalPolicy, fn func(ctx context.Context) error,
) error {
	if _, err := m.must(ctx, action, ref.SRN()); err != nil {
		return err
	}
	if !slices.Contains(api.PrincipalTypes, ref.Type) {
		return api.ErrNotFound
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		if err := m.exists(ctx, ref); err != nil {
			return err
		}
		if err := fn(ctx); err != nil {
			return err
		}
		data.Principal = string(ref.Type) + "/" + ref.ID
		return m.publish(ctx, event.Draft(ref.SRN(), data))
	})
}

// AttachPolicy attaches a managed policy to a person, group or token.
func (m *Module) AttachPolicy(ctx context.Context, ref api.PrincipalRef, id string) error {
	return m.changePrincipal(ctx, kernel.AttachPolicy, ref, api.EventPolicyAttached, api.PrincipalPolicy{Policy: id}, func(ctx context.Context) error {
		if err := m.attachable(ctx, id, kernel.KindIdentity); err != nil {
			return err
		}
		return m.st.Attach(ctx, store.Attachment{Principal: ref, PolicyID: id}, m.clock()) //nolint:wrapcheck // the store names it
	})
}

// DetachPolicy detaches one.
func (m *Module) DetachPolicy(ctx context.Context, ref api.PrincipalRef, id string) error {
	return m.changePrincipal(ctx, kernel.DetachPolicy, ref, api.EventPolicyDetached, api.PrincipalPolicy{Policy: id}, func(ctx context.Context) error {
		if ref.Type == api.PrincipalGroup && slices.ContainsFunc(policy.BuiltInGroupPolicies(ref.ID),
			func(mp policy.Managed) bool { return mp.Name == id }) {
			return &api.ConflictError{Kind: api.ErrConflict, Detail: id + " is built into the " + ref.ID + " group"}
		}
		return m.st.Detach(ctx, store.Attachment{Principal: ref, PolicyID: id}) //nolint:wrapcheck // the store names it
	})
}

// PutInlinePolicy adds or replaces an inline policy.
func (m *Module) PutInlinePolicy(ctx context.Context, ref api.PrincipalRef, name, document string) (api.InlinePolicy, error) {
	out := api.InlinePolicy{Name: name, Document: document, UpdatedAt: m.clock(), Via: "direct"}
	err := m.changePrincipal(ctx, kernel.PutInlinePolicy, ref, api.EventInlinePolicySaved, api.PrincipalPolicy{Name: name}, func(ctx context.Context) error {
		var problems []string
		if !policyName.MatchString(name) {
			problems = append(problems, "an inline policy's name is 1 to 128 letters, digits and +=,.@_-")
		}
		if err := invalid(problems); err != nil {
			return err
		}
		if err := checkDocument(document, kernel.KindIdentity); err != nil {
			return err
		}
		return m.st.PutInline(ctx, store.InlineRecord{Principal: ref, Name: name, Document: document, UpdatedAt: out.UpdatedAt}) //nolint:wrapcheck // the store names it
	})
	return out, err
}

// DeleteInlinePolicy deletes one.
func (m *Module) DeleteInlinePolicy(ctx context.Context, ref api.PrincipalRef, name string) error {
	return m.changePrincipal(ctx, kernel.DeleteInlinePolicy, ref, api.EventInlinePolicyDeleted, api.PrincipalPolicy{Name: name}, func(ctx context.Context) error {
		return m.st.DeleteInline(ctx, ref, name) //nolint:wrapcheck // the store names it
	})
}

var errGroupBoundary = &api.InvalidError{Kind: api.ErrInvalid, Problems: []string{
	"groups can't have a permissions boundary; set one on a person or an application token",
}}

// PutBoundary sets a person's or token's permissions boundary: the most
// their identity policies can grant, whatever they say.
func (m *Module) PutBoundary(ctx context.Context, ref api.PrincipalRef, id string) error {
	if ref.Type == api.PrincipalGroup {
		return errGroupBoundary
	}
	return m.changePrincipal(ctx, kernel.PutBoundary, ref, api.EventBoundarySet, api.PrincipalPolicy{Policy: id}, func(ctx context.Context) error {
		if err := m.attachable(ctx, id, kernel.KindIdentity); err != nil {
			return err
		}
		return m.st.SetBoundary(ctx, store.Attachment{Principal: ref, PolicyID: id}, m.clock()) //nolint:wrapcheck // the store names it
	})
}

// DeleteBoundary removes it.
func (m *Module) DeleteBoundary(ctx context.Context, ref api.PrincipalRef) error {
	if ref.Type == api.PrincipalGroup {
		return errGroupBoundary
	}
	return m.changePrincipal(ctx, kernel.DeleteBoundary, ref, api.EventBoundaryRemoved, api.PrincipalPolicy{}, func(ctx context.Context) error {
		return m.st.DeleteBoundary(ctx, ref) //nolint:wrapcheck // the store names it
	})
}

// targetName is a guardrail target's name: the organisation, or a site's
// path in the place tree.
func (m *Module) targetName(ctx context.Context, t kernel.SRN) string {
	if t == kernel.OrganisationSRN {
		return "Organisation"
	}
	_, _, res, _ := t.Parts()
	return res
}

// validTarget is the organisation, or a site the place tree knows.
func (m *Module) validTarget(ctx context.Context, t kernel.SRN) error {
	if t == kernel.OrganisationSRN {
		return nil
	}
	tree, err := m.Places(ctx)
	if err != nil {
		return err
	}
	for p := range tree.Parent {
		if p.Kind == kernel.PlaceSite && tree.PlaceSRN(p) == t {
			return nil
		}
	}
	return invalid([]string{fmt.Sprintf("a guardrail is attached to %s or a site's SRN, not %s", kernel.OrganisationSRN, t)})
}

// Guardrails are every guardrail attachment.
func (m *Module) Guardrails(ctx context.Context) ([]api.Guardrail, error) {
	if _, err := m.must(ctx, kernel.ListGuardrails, kernel.OrganisationSRN); err != nil {
		return nil, err
	}
	gs, err := m.st.Guardrails(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := make([]api.Guardrail, len(gs))
	for i, g := range gs {
		out[i] = api.Guardrail{
			PolicyID: g.PolicyID, PolicySRN: policySRN(g.PolicyID), Target: g.Target,
			TargetName: m.targetName(ctx, g.Target), AttachedAt: g.AttachedAt,
		}
	}
	return out, nil
}

// AttachGuardrail attaches a guardrail policy to the organisation or a site.
func (m *Module) AttachGuardrail(ctx context.Context, id string, target kernel.SRN) (api.Guardrail, error) {
	if _, err := m.must(ctx, kernel.AttachGuardrail, target); err != nil {
		return api.Guardrail{}, err
	}
	if err := m.validTarget(ctx, target); err != nil {
		return api.Guardrail{}, err
	}
	if err := m.attachable(ctx, id, kernel.KindGuardrail); err != nil {
		return api.Guardrail{}, err
	}
	g := store.GuardrailRecord{PolicyID: id, Target: target, AttachedAt: m.clock()}
	err := m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.AttachGuardrail(ctx, g); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventGuardrailAttached.Draft(target, api.GuardrailEvent{Policy: id, Target: target}))
	})
	return api.Guardrail{
		PolicyID: id, PolicySRN: policySRN(id), Target: target, TargetName: m.targetName(ctx, target),
		AttachedAt: g.AttachedAt,
	}, err //nolint:wrapcheck // from the transaction's steps
}

// DetachGuardrail detaches one.
func (m *Module) DetachGuardrail(ctx context.Context, id string, target kernel.SRN) error {
	if _, err := m.must(ctx, kernel.DetachGuardrail, target); err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		if err := m.st.DetachGuardrail(ctx, id, target); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventGuardrailDetached.Draft(target, api.GuardrailEvent{Policy: id, Target: target}))
	})
}

// simulated is the principal ref would be, as a request would see it.
func (m *Module) simulated(ctx context.Context, ref api.PrincipalRef, method string) (api.Principal, error) {
	switch ref.Type {
	case api.PrincipalUser:
		u, err := m.st.UserByID(ctx, ref.ID)
		if err != nil {
			return api.Principal{}, err //nolint:wrapcheck // the store names it
		}
		return m.principal(ctx, u, api.Via(method))
	case api.PrincipalGroup:
		// A group is simulated as a member holding nothing else.
		ps, err := m.heldPolicies(ctx, api.PrincipalRef{}, []string{ref.ID})
		if err != nil {
			return api.Principal{}, err
		}
		return withPolicies(api.Principal{ID: "member-of-" + ref.ID, Kind: api.KindUser, Name: ref.ID, Via: api.Via(method)},
			ps, []string{ref.ID}), nil
	default:
		ts, err := m.st.Tokens(ctx, api.TokenApplication, "")
		if err != nil {
			return api.Principal{}, err //nolint:wrapcheck // the store names it
		}
		i := slices.IndexFunc(ts, func(t api.Token) bool { return t.ID == ref.ID })
		if i < 0 {
			return api.Principal{}, api.ErrNotFound
		}
		ps, err := m.heldPolicies(ctx, ref, nil)
		if err != nil {
			return api.Principal{}, err
		}
		return withPolicies(api.Principal{ID: ref.ID, Kind: api.KindApplication, Name: ts[i].Name, Via: api.Via(method)},
			ps, []string{}), nil
	}
}

// MaxSimulations bounds actions times resources in one simulation.
const MaxSimulations = 500

// Simulate decides each action on each resource as the principal, as
// IAM's policy simulator does, without recording anything.
func (m *Module) Simulate(ctx context.Context, in api.SimulationInput) (api.Simulation, error) {
	if _, err := m.must(ctx, kernel.SimulatePolicy, in.Principal.SRN()); err != nil {
		return api.Simulation{}, err
	}
	var problems []string
	if !slices.Contains(api.PrincipalTypes, in.Principal.Type) || in.Principal.ID == "" {
		problems = append(problems, "principal must name a user, group or token")
	}
	actions := kernel.ExpandActions(in.Actions)
	if len(actions) == 0 {
		problems = append(problems, "actions must name at least one action; wildcards are expanded")
	}
	resources := in.Resources
	if len(resources) == 0 {
		resources = []string{"*"}
	}
	for _, r := range resources {
		if _, _, _, ok := kernel.SRN(r).Parts(); !ok && r != "*" {
			problems = append(problems, fmt.Sprintf("%q is not an SRN", r))
		}
	}
	if len(actions)*len(resources) > MaxSimulations {
		problems = append(problems, fmt.Sprintf("at most %d action and resource pairs at once", MaxSimulations))
	}
	if err := invalid(problems); err != nil {
		return api.Simulation{}, err
	}
	method := in.AuthMethod
	if method == "" {
		method = string(api.ViaSession)
		if in.Principal.Type == api.PrincipalToken {
			method = string(api.ViaToken)
		}
	}
	p, err := m.simulated(ctx, in.Principal, method)
	if err != nil {
		return api.Simulation{}, err
	}
	gs, err := m.guardrails(ctx)
	if err != nil {
		return api.Simulation{}, err
	}
	now := in.CurrentTime
	if now.IsZero() {
		now = m.clock()
	}
	out := api.Simulation{Results: []api.SimulationResult{}, Cedar: map[string]string{}}
	for _, a := range actions {
		c, err := authz.Compile(p, gs, a)
		if err != nil {
			return api.Simulation{}, invalid([]string{err.Error()})
		}
		out.Cedar[string(a)] = strings.Join(c.Text, "\n\n")
		for _, r := range resources {
			d, err := c.Decide(authz.Request{
				Principal: p, Guardrails: gs, Action: a, Resource: kernel.SRN(r), Now: now,
				Secure: api.SecureFrom(ctx),
			})
			if err != nil {
				return api.Simulation{}, invalid([]string{err.Error()})
			}
			out.Results = append(out.Results, api.SimulationResult{Action: a, Resource: kernel.SRN(r), Decision: d})
		}
	}
	return out, nil
}

// LastAccessed is when a person or token last had each action allowed.
func (m *Module) LastAccessed(ctx context.Context, ref api.PrincipalRef) ([]api.LastAccess, error) {
	if _, err := m.must(ctx, kernel.GetLastAccessed, ref.SRN()); err != nil {
		return nil, err
	}
	if ref.Type != api.PrincipalGroup {
		return m.st.LastAccessed(ctx, ref) //nolint:wrapcheck // the store names it
	}
	return m.groupLastAccessed(ctx, ref.ID)
}

// groupLastAccessed is, for each action the group's policies allow, when
// any member last had it allowed. Access is recorded per person, not per
// policy, so a member may have been allowed it by another of their
// policies; the admin page says so.
func (m *Module) groupLastAccessed(ctx context.Context, id string) ([]api.LastAccess, error) {
	if err := m.groupExists(ctx, id); err != nil {
		return nil, err
	}
	ps, err := m.heldPolicies(ctx, api.PrincipalRef{}, []string{id})
	if err != nil {
		return nil, err
	}
	allowed := policy.Coarse(ps)
	members, err := m.st.Members(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	newest := map[kernel.Action]api.LastAccess{}
	for _, u := range members {
		seen, err := m.st.LastAccessed(ctx, api.PrincipalRef{Type: api.PrincipalUser, ID: u.ID})
		if err != nil {
			return nil, err //nolint:wrapcheck // the store names it
		}
		for _, a := range seen {
			if !slices.Contains(allowed, a.Action) {
				continue
			}
			if was, ok := newest[a.Action]; !ok || a.At.After(was.At) {
				newest[a.Action] = a
			}
		}
	}
	out := slices.Collect(maps.Values(newest))
	slices.SortFunc(out, func(a, b api.LastAccess) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return strings.Compare(string(a.Action), string(b.Action))
	})
	return out, nil
}

// jsonIndent is a document as an administrator reads it.
func jsonIndent(d kernel.Document) (string, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	return string(b), err //nolint:wrapcheck // a document always marshals
}
