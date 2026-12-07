package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var (
	_ api.Access      = (*Module)(nil)
	_ api.Permissions = (*Module)(nil)
	_ api.Authorizer  = (*Module)(nil)
)

// MaxGroupName bounds a group named in an assignment; Entra and Google
// group names and addresses are well under it.
const MaxGroupName = 256

// below drops the capabilities that only mean something for the whole
// organisation, from a role held at a site, building or floor. The
// built-in Editor and Viewer include tokens.own, and an editor of one floor
// is the commonest assignment there is, so refusing every role with an
// org-only capability below the organisation would refuse it; instead those
// capabilities are simply not held there. A role changed after it was
// assigned is covered the same way, so it can't widen a site's grant into
// people or sign-in.
func below(cs []api.Capability) []api.Capability {
	return slices.DeleteFunc(slices.Clone(cs), func(c api.Capability) bool { return c.OrgOnly() })
}

// grants are a principal's assignments, directly and through groups, with
// what each role allows. An assignment of a role that no longer exists
// grants nothing.
func (m *Module) grants(ctx context.Context, principalType, id string, groups []string) ([]api.Grant, error) {
	as, err := m.st.AssignmentsFor(ctx, principalType, id, groups)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]api.Grant, 0, len(as))
	for _, a := range as {
		i := slices.IndexFunc(roles, func(r api.Role) bool { return r.ID == a.RoleID })
		if i < 0 {
			continue
		}
		caps := roles[i].Capabilities
		if a.Scope != kernel.Organisation {
			caps = below(caps)
		}
		g := api.Grant{
			ID: a.ID, Role: a.RoleID, Capabilities: slices.Clone(caps), Scope: a.Scope,
			From: a.ValidFrom, Until: a.ValidUntil,
		}
		if a.PrincipalType == api.PrincipalGroup {
			g.Group = a.PrincipalID
		}
		out = append(out, g)
	}
	return out, nil
}

// UsePlaces sets where the place tree comes from, for a module built
// before the places were opened.
func (m *Module) UsePlaces(places func(ctx context.Context) (api.PlaceTree, error)) {
	m.places = places
}

func (m *Module) tree(ctx context.Context) (api.PlaceTree, error) {
	if m.places == nil {
		return api.PlaceTree{}, nil
	}
	t, err := m.places(ctx)
	if err != nil {
		return t, fmt.Errorf("places: %w", err)
	}
	return t, nil
}

// Authorize decides, with Cedar, whether the context's principal may use c
// at the place at.
func (m *Module) Authorize(ctx context.Context, c api.Capability, at api.Place) (api.Decision, error) {
	p, ok := api.PrincipalFrom(ctx)
	if !ok {
		return api.Decision{Reasons: []string{}}, nil
	}
	t, err := m.tree(ctx)
	if err != nil {
		return api.Decision{Reasons: []string{}}, err
	}
	d, err := authz.Decide(p, c, at, t, m.clock())
	if err != nil {
		m.log.Error("authorization failed to evaluate; denying", "capability", c, "place", at.String(), "err", err)
	}
	return d, err //nolint:wrapcheck // authz names it
}

// Scopes is where the context's principal holds c now.
func (m *Module) Scopes(ctx context.Context, c api.Capability) (api.Scope, error) {
	p, _ := api.PrincipalFrom(ctx)
	t, err := m.tree(ctx)
	if err != nil {
		return api.Scope{}, err
	}
	return authz.Scopes(p, c, t, m.clock()), nil
}

// PlanPlace is the place a plan is held from: its floor, or the
// organisation while it is on none.
func (m *Module) PlanPlace(ctx context.Context, planID string) (api.Place, error) {
	t, err := m.tree(ctx)
	return t.PlanPlace(planID), err
}

// MyPermissions is where the signed-in principal holds each capability.
func (m *Module) MyPermissions(ctx context.Context) ([]api.Permission, error) {
	if _, ok := api.PrincipalFrom(ctx); !ok {
		return nil, api.ErrUnauthenticated
	}
	out := []api.Permission{}
	for _, c := range api.Capabilities {
		s, err := m.Scopes(ctx, c)
		if err != nil {
			return nil, err
		}
		if s.All || len(s.Places) > 0 {
			out = append(out, api.Permission{Capability: c, Everywhere: s.All, Places: s.Places})
		}
	}
	return out, nil
}

// Assignments lists role assignments.
func (m *Module) Assignments(ctx context.Context, q api.AssignmentQuery) ([]api.Assignment, error) {
	if _, err := admin(ctx); err != nil {
		return nil, err
	}
	return m.st.Assignments(ctx, q) //nolint:wrapcheck // the store names it
}

// CreateAssignment gives a role to a person, group or application at a
// place.
func (m *Module) CreateAssignment(ctx context.Context, in api.AssignmentInput) (api.Assignment, error) {
	p, err := admin(ctx)
	if err != nil {
		return api.Assignment{}, err
	}
	if err := m.checkAssignment(ctx, p, in); err != nil {
		return api.Assignment{}, err
	}
	a := api.Assignment{
		ID: store.NewAssignmentID(), PrincipalType: in.PrincipalType, PrincipalID: in.PrincipalID, RoleID: in.RoleID,
		Scope: in.Scope, ValidFrom: in.ValidFrom, ValidUntil: in.ValidUntil, Origin: api.OriginDirect,
		CreatedBy: p.Actor(), CreatedAt: m.clock(),
	}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreateAssignment(ctx, a); err != nil {
			if errors.Is(err, api.ErrConflict) {
				return &api.ConflictError{Kind: api.ErrConflict, Detail: "they already hold that role there"}
			}
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "assignment.create", in.PrincipalType+":"+in.PrincipalID,
			fmt.Sprintf("%s %s at %s%s", a.ID, a.RoleID, a.Scope, dates(a)))
	})
	if err != nil {
		return api.Assignment{}, err //nolint:wrapcheck // from the transaction's steps
	}
	return m.st.Assignment(ctx, a.ID) //nolint:wrapcheck // the store names it
}

func dates(a api.Assignment) string {
	var s string
	if a.ValidFrom != nil {
		s += " from " + a.ValidFrom.UTC().Format("2006-01-02 15:04")
	}
	if a.ValidUntil != nil {
		s += " until " + a.ValidUntil.UTC().Format("2006-01-02 15:04")
	}
	return s
}

func (m *Module) checkAssignment(ctx context.Context, p api.Principal, in api.AssignmentInput) error {
	var problems []string
	switch in.PrincipalType {
	case api.PrincipalUser:
		if _, err := m.st.UserByID(ctx, in.PrincipalID); errors.Is(err, api.ErrNotFound) {
			problems = append(problems, "there is no such person")
		} else if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
	case api.PrincipalApplication:
		toks, err := m.st.Tokens(ctx, api.TokenApplication, "")
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if !slices.ContainsFunc(toks, func(t api.Token) bool { return t.ID == in.PrincipalID }) {
			problems = append(problems, "there is no such application token")
		}
	case api.PrincipalGroup:
		if strings.TrimSpace(in.PrincipalID) == "" || utf8.RuneCountInString(in.PrincipalID) > MaxGroupName {
			problems = append(problems, fmt.Sprintf("a group's name must be 1 to %d characters", MaxGroupName))
		}
	default:
		problems = append(problems, fmt.Sprintf("principalType must be one of %v", api.PrincipalTypes))
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(roles, func(r api.Role) bool { return r.ID == in.RoleID })
	if i < 0 {
		problems = append(problems, fmt.Sprintf("role %q does not exist", in.RoleID))
	} else if in.Scope != kernel.Organisation && len(below(roles[i].Capabilities)) == 0 {
		problems = append(problems, fmt.Sprintf("%s only has capabilities held across the organisation, "+
			"so it can only be given to the organisation", roles[i].Name))
	}
	problems = append(problems, m.checkScope(ctx, in.Scope)...)
	if in.ValidFrom != nil && in.ValidUntil != nil && !in.ValidUntil.After(*in.ValidFrom) {
		problems = append(problems, "validUntil must be after validFrom")
	}
	if in.ValidUntil != nil && !in.ValidUntil.After(m.clock()) {
		problems = append(problems, "validUntil must be in the future")
	}
	if err := invalid(problems); err != nil {
		return err
	}
	// Separation of duties: whoever grants access can't grant it to
	// themselves, directly or through a group they're in.
	if in.PrincipalType == api.PrincipalUser && p.Kind == api.KindUser && in.PrincipalID == p.ID ||
		in.PrincipalType == api.PrincipalGroup && slices.Contains(p.Groups, in.PrincipalID) {
		return &api.ConflictError{Kind: api.ErrConflict, Detail: "nobody can assign a role to themselves; ask another administrator"}
	}
	return nil
}

func (m *Module) checkScope(ctx context.Context, at api.Place) []string {
	if at == kernel.Organisation {
		return nil
	}
	if !slices.Contains(kernel.PlaceKinds, at.Kind) || at.ID == "" || at.Kind == kernel.PlaceOrganisation {
		return []string{"scope must be the organisation, or a site, building or floor"}
	}
	t, err := m.tree(ctx)
	if err != nil {
		return []string{"the places can't be read now; try again"}
	}
	if _, ok := t.Parent[at]; !ok {
		return []string{fmt.Sprintf("there is no %s %q", at.Kind, at.ID)}
	}
	return nil
}

// DeleteAssignment removes a role assignment. The last undated
// organisation-wide administrator can't be removed this way, as on the
// people page.
func (m *Module) DeleteAssignment(ctx context.Context, id string) error {
	p, err := admin(ctx)
	if err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		a, err := m.st.Assignment(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if a.RoleID == api.RoleAdministrator && a.PrincipalType == api.PrincipalUser &&
			a.Scope == kernel.Organisation && a.ValidUntil == nil {
			n, err := m.st.HoldersOf(ctx, api.RoleAdministrator)
			if err != nil {
				return err //nolint:wrapcheck // the store names it
			}
			if n <= 1 {
				return &api.ConflictError{Kind: api.ErrConflict, Detail: "this is the last active administrator; make someone else one first"}
			}
		}
		if err := m.st.DeleteAssignment(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "assignment.delete", a.PrincipalType+":"+a.PrincipalID,
			fmt.Sprintf("%s %s at %s", a.ID, a.RoleID, a.Scope))
	})
}

// Groups are what a role can be assigned to: groups people were in at
// their last sign-in, those assignments name, and those provider mappings
// name.
func (m *Module) Groups(ctx context.Context) ([]string, error) {
	if _, err := admin(ctx); err != nil {
		return nil, err
	}
	out, err := m.st.KnownGroups(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	ps, err := m.st.Providers(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for _, p := range ps {
		for _, g := range p.GroupRoles {
			out = append(out, g.Group)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Check answers whether a person may use a capability at a place, and which
// assignments allow it, as their next request would be decided.
func (m *Module) Check(ctx context.Context, in api.CheckInput) (api.Decision, error) {
	if _, err := admin(ctx); err != nil {
		return api.Decision{}, err
	}
	var problems []string
	if !slices.Contains(api.Capabilities, in.Capability) {
		problems = append(problems, fmt.Sprintf("capability %q does not exist", in.Capability))
	}
	problems = append(problems, m.checkScope(ctx, in.Place)...)
	if err := invalid(problems); err != nil {
		return api.Decision{}, err
	}
	u, err := m.st.UserByID(ctx, in.UserID)
	if err != nil {
		return api.Decision{}, err //nolint:wrapcheck // the store names it
	}
	if u.Status != api.StatusActive {
		return api.Decision{Reasons: []string{}}, nil
	}
	who, err := m.principal(ctx, u, api.ViaSession)
	if err != nil {
		return api.Decision{}, err
	}
	t, err := m.tree(ctx)
	if err != nil {
		return api.Decision{}, err
	}
	at := m.clock()
	if in.At != nil {
		at = *in.At
	}
	return authz.Decide(who, in.Capability, in.Place, t, at) //nolint:wrapcheck // authz names it
}
