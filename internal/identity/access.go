package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

var (
	_ api.Authorizer  = (*Module)(nil)
	_ api.AccessAdmin = (*Module)(nil)
)

// snapshot is one read of every relationship, as a graph and a Cedar
// authorizer over it. Each request takes its own, so what it checks is
// consistent and a change is seen by the next request without any cache to
// clear.
type snapshot struct {
	graph     *core.Graph
	auth      *authz.Authorizer
	relations []api.RelationDef
}

func (m *Module) snapshot(ctx context.Context) (*snapshot, error) {
	roles, err := m.roles(ctx)
	if err != nil {
		return nil, err
	}
	tuples, err := m.st.Tuples(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	rels := core.Relations(roles)
	g := core.Build(rels, tuples, m.clock())
	return &snapshot{graph: g, auth: authz.New(m.policies, g), relations: rels}, nil
}

// subjectOf is the principal as a relationship's subject.
func subjectOf(p api.Principal) string {
	switch p.Kind {
	case api.KindUser:
		return api.TypeUser + ":" + p.ID
	case api.KindApplication:
		return api.TypeApplication + ":" + p.ID
	}
	return api.Anyone
}

// holdings are what subject may do everywhere (held on the organisation)
// and somewhere (held on at least one record).
func (m *Module) holdings(ctx context.Context, subject string) (everywhere, somewhere []api.Capability, err error) {
	s, err := m.snapshot(ctx)
	if err != nil {
		return nil, nil, err
	}
	everywhere, somewhere = []api.Capability{}, []api.Capability{}
	held := s.graph.Holds(subject)
	for obj, cs := range held {
		for _, c := range cs {
			if obj == api.OrganisationObject {
				everywhere = append(everywhere, c)
			}
			if !slices.Contains(somewhere, c) {
				somewhere = append(somewhere, c)
			}
		}
	}
	order := func(a, b api.Capability) int {
		return slices.Index(api.Capabilities, a) - slices.Index(api.Capabilities, b)
	}
	slices.SortFunc(everywhere, order)
	slices.SortFunc(somewhere, order)
	return everywhere, somewhere, nil
}

type checker struct {
	snap    *snapshot
	subject string
}

func (c checker) Check(cap api.Capability, object string, attrs api.Attrs) api.Decision {
	return c.snap.auth.Check(c.subject, cap, object, attrs)
}

// For is a checker for the context's principal.
func (m *Module) For(ctx context.Context) (api.Checker, error) {
	p, ok := api.PrincipalFrom(ctx)
	if !ok {
		return nil, api.ErrUnauthenticated
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return checker{snap: s, subject: subjectOf(p)}, nil
}

// Own records that the person uploading object owns it. Applications own
// nothing: their uploads are reached through what they hold.
func (m *Module) Own(ctx context.Context, object string) error {
	p, ok := api.PrincipalFrom(ctx)
	if !ok || p.Kind != api.KindUser {
		return nil
	}
	t := api.Tuple{
		Object: object, Relation: api.RelOwner, Subject: subjectOf(p),
		Origin: api.OriginSystem, CreatedBy: p.Actor(), CreatedAt: m.clock(),
	}
	if err := m.st.WriteTuple(ctx, t); err != nil && !errors.Is(err, api.ErrConflict) {
		return err //nolint:wrapcheck // the store names it
	}
	return nil
}

// Disown removes every relationship of an object that no longer exists.
func (m *Module) Disown(ctx context.Context, object string) error {
	return m.st.DeleteObject(ctx, object) //nolint:wrapcheck // the store names it
}

// SyncParents makes the parent relationships the places as they now are.
func (m *Module) SyncParents(ctx context.Context, parents []api.Tuple) error {
	for _, t := range parents {
		if _, _, ok := core.Object(t.Object); !ok || t.Relation != api.RelParent {
			return invalid([]string{"not a parent relationship: " + core.String(t)})
		}
	}
	return m.st.ReplaceParents(ctx, parents, m.clock()) //nolint:wrapcheck // the store names it
}

// Schema is the types and relations relationships are read through.
func (m *Module) Schema(ctx context.Context) (api.Schema, error) {
	if _, err := admin(ctx); err != nil {
		return api.Schema{}, err
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return api.Schema{}, err
	}
	return api.Schema{
		Version: core.SchemaVersion, Types: core.Types(), Relations: core.Relations(roles), Cedar: authz.Text(),
	}, nil
}

// Relationships is the relationships q matches.
func (m *Module) Relationships(ctx context.Context, q api.TupleQuery) ([]api.Tuple, error) {
	if _, err := admin(ctx); err != nil {
		return nil, err
	}
	all, err := m.st.Tuples(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := []api.Tuple{}
	for _, t := range all {
		if (q.Object == "" || t.Object == q.Object) && (q.Relation == "" || t.Relation == q.Relation) &&
			(q.Subject == "" || t.Subject == q.Subject) {
			out = append(out, t)
		}
	}
	return out, nil
}

// Grant adds a relationship. Nobody may grant themselves anything, directly
// or through a group they are in: whoever administers access can't widen
// their own.
func (m *Module) Grant(ctx context.Context, t api.Tuple) (api.Tuple, error) {
	p, err := admin(ctx)
	if err != nil {
		return api.Tuple{}, err
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return api.Tuple{}, err
	}
	now := m.clock()
	problems := core.CheckTuple(t, s.relations, now)
	if len(problems) == 0 {
		problems = m.subjectExists(ctx, t.Subject)
	}
	if err := invalid(problems); err != nil {
		return api.Tuple{}, err
	}
	if s.reaches(subjectOf(p), t.Subject) {
		return api.Tuple{}, &api.ConflictError{
			Kind: api.ErrConflict, Detail: "you can't grant yourself access, directly or through a group you are in; ask another administrator",
		}
	}
	t.Origin, t.CreatedBy, t.CreatedAt = api.OriginDirect, p.Actor(), now
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.WriteTuple(ctx, t); err != nil {
			if errors.Is(err, api.ErrConflict) {
				return &api.ConflictError{Kind: api.ErrConflict, Detail: "that relationship already exists"}
			}
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "relationship.grant", t.Object, core.String(t)+until(t))
	})
	return t, err //nolint:wrapcheck // from the transaction's steps
}

func until(t api.Tuple) string {
	if t.ValidUntil == nil {
		return ""
	}
	return " until " + t.ValidUntil.Format("2006-01-02 15:04 MST")
}

// reaches is whether from is subject, or is in subject's set.
func (s *snapshot) reaches(from, subject string) bool {
	return s.graph.Reaches(from, subject)
}

func (m *Module) subjectExists(ctx context.Context, subject string) []string {
	typ, id, _, _ := core.Subject(subject)
	switch typ {
	case api.TypeUser:
		if _, err := m.st.UserByID(ctx, id); err != nil {
			return []string{"there is no such person: " + id}
		}
	case api.TypeApplication:
		apps, err := m.st.Tokens(ctx, api.TokenApplication, "")
		if err != nil || !slices.ContainsFunc(apps, func(a api.Token) bool { return a.ID == id }) {
			return []string{"there is no such application: " + id}
		}
	}
	return nil
}

// Revoke removes a relationship, unless it would leave nobody able to
// administer people.
func (m *Module) Revoke(ctx context.Context, t api.Tuple) error {
	p, err := admin(ctx)
	if err != nil {
		return err
	}
	if t.Relation == api.RelParent {
		return invalid([]string{"parents come from the places; move the place instead"})
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		if err := m.st.DeleteTuple(ctx, t); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.keepAccessAdministered(ctx); err != nil {
			return err
		}
		return m.audit(ctx, p.Actor(), "relationship.revoke", t.Object, core.String(t))
	})
}

// keepAccessAdministered refuses the state the transaction has reached if
// no active person may administer people any more, by any path.
func (m *Module) keepAccessAdministered(ctx context.Context) error {
	s, err := m.snapshot(ctx)
	if err != nil {
		return err
	}
	people, err := m.st.ActiveUsers(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	for _, id := range people {
		if slices.Contains(s.graph.Holds(api.TypeUser + ":" + id)[api.OrganisationObject], api.IdentityManage) {
			return nil
		}
	}
	return &api.ConflictError{Kind: api.ErrConflict, Detail: "nobody would be left able to manage people; give someone else that first"}
}

func checkCapability(c api.Capability) error {
	if !slices.Contains(api.Capabilities, c) {
		return invalid([]string{fmt.Sprintf("capability %q does not exist", c)})
	}
	return nil
}

// Explain is whether subject may do c to object, and why.
func (m *Module) Explain(ctx context.Context, subject string, c api.Capability, object string) (api.Decision, error) {
	if _, err := admin(ctx); err != nil {
		return api.Decision{}, err
	}
	if err := checkCapability(c); err != nil {
		return api.Decision{}, err
	}
	if _, _, _, ok := core.Subject(subject); !ok {
		return api.Decision{}, invalid([]string{"subject must be user:id, application:id or group:id#member"})
	}
	if _, _, ok := core.Object(object); !ok {
		return api.Decision{}, invalid([]string{"object must be type:id"})
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return api.Decision{}, err
	}
	return s.auth.Check(subject, c, object, nil), nil
}

// WhatCan is every object subject may do c to.
func (m *Module) WhatCan(ctx context.Context, subject string, c api.Capability) ([]api.Reach, error) {
	if _, err := admin(ctx); err != nil {
		return nil, err
	}
	if err := checkCapability(c); err != nil {
		return nil, err
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return s.graph.WhatCan(subject, c), nil
}

// WhoCan is every subject that may do c to object.
func (m *Module) WhoCan(ctx context.Context, object string, c api.Capability) ([]api.Reach, error) {
	if _, err := admin(ctx); err != nil {
		return nil, err
	}
	if err := checkCapability(c); err != nil {
		return nil, err
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return s.graph.WhoCan(object, c), nil
}

// MyAccess is what the context's principal may do to each object it reaches.
func (m *Module) MyAccess(ctx context.Context) (map[string][]api.Capability, error) {
	p, ok := api.PrincipalFrom(ctx)
	if !ok {
		return nil, api.ErrUnauthenticated
	}
	s, err := m.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	out := s.graph.Holds(subjectOf(p))
	for obj := range out {
		if strings.HasPrefix(obj, api.TypeGroup+":") {
			delete(out, obj)
		}
	}
	return out, nil
}

// Owners is each owned object's owner's name, or their id if they have
// gone.
func (m *Module) Owners(ctx context.Context) (map[string]string, error) {
	all, err := m.st.Tuples(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := map[string]string{}
	names := map[string]string{}
	for _, t := range all {
		typ, id, _, _ := core.Subject(t.Subject)
		if t.Relation != api.RelOwner || typ != api.TypeUser {
			continue
		}
		if _, ok := names[id]; !ok {
			names[id] = id
			if u, err := m.st.UserByID(ctx, id); err == nil {
				names[id] = u.Name
			}
		}
		out[t.Object] = names[id]
	}
	return out, nil
}
