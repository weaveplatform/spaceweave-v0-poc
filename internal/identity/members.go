package identity

import (
	"context"
	"errors"
	"slices"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// MaxAddMembers is how many people one request may add to a group.
const MaxAddMembers = 100

// Roles is every group, built-in first, with how many people are in each
// and the names of the managed policies attached to it.
func (m *Module) Roles(ctx context.Context) ([]api.Role, error) {
	if _, err := m.must(ctx, kernel.ListGroups, group("*")); err != nil {
		return nil, err
	}
	all, err := m.roles(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := m.st.MemberCounts(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	docs, err := m.documents(ctx)
	if err != nil {
		return nil, err
	}
	atts, err := m.st.Attachments(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	for i := range all {
		g := &all[i]
		g.MemberCount, g.Policies = counts[g.ID], []string{}
		for _, mp := range policy.BuiltInGroupPolicies(g.ID) {
			g.Policies = append(g.Policies, mp.Name)
		}
		for _, a := range atts {
			if a.Principal.Type != api.PrincipalGroup || a.Principal.ID != g.ID {
				continue
			}
			if p, ok := docs.policy(a.PolicyID, kernel.KindIdentity, ""); ok {
				g.Policies = append(g.Policies, p.Name)
			}
		}
	}
	return all, nil
}

// Members are a group's people, by name.
func (m *Module) Members(ctx context.Context, groupID string) ([]api.GroupMember, error) {
	if _, err := m.must(ctx, kernel.GetGroup, group(groupID)); err != nil {
		return nil, err
	}
	if err := m.groupExists(ctx, groupID); err != nil {
		return nil, err
	}
	return m.members(ctx, groupID)
}

func (m *Module) members(ctx context.Context, groupID string) ([]api.GroupMember, error) {
	ms, err := m.st.Members(ctx, groupID)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := make([]api.GroupMember, len(ms))
	for i, r := range ms {
		out[i] = api.GroupMember{ID: r.ID, Name: r.Name, Email: r.Email, Status: r.Status, AddedAt: r.AddedAt}
	}
	return out, nil
}

func (m *Module) groupExists(ctx context.Context, id string) error {
	all, err := m.roles(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(r api.Role) bool { return r.ID == id }) {
		return api.ErrNotFound
	}
	return nil
}

// AddMembers puts people in a group, each change audited; people already
// in it are left as they are. It answers with the group's members.
func (m *Module) AddMembers(ctx context.Context, groupID string, userIDs []string) ([]api.GroupMember, error) {
	if _, err := m.must(ctx, kernel.AddUserToGroup, group(groupID)); err != nil {
		return nil, err
	}
	if err := m.groupExists(ctx, groupID); err != nil {
		return nil, err
	}
	switch {
	case len(userIDs) == 0:
		return nil, invalid([]string{"choose at least one person to add"})
	case len(userIDs) > MaxAddMembers:
		return nil, invalid([]string{"add at most 100 people at a time"})
	}
	err := m.st.Tx(ctx, func(ctx context.Context) error {
		for _, id := range slices.Compact(slices.Sorted(slices.Values(userIDs))) {
			u, err := m.st.UserByID(ctx, id)
			if errors.Is(err, api.ErrNotFound) {
				return invalid([]string{"nobody has the id " + id})
			}
			if err != nil {
				return err //nolint:wrapcheck // the store names it
			}
			if slices.Contains(u.Roles, groupID) {
				continue
			}
			if err := m.st.AddMember(ctx, groupID, id, m.clock()); err != nil {
				return err //nolint:wrapcheck // the store names it
			}
			if err := m.publish(ctx, api.EventMemberAdded.Draft(group(groupID), api.Membership{Group: groupID, User: id})); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err //nolint:wrapcheck // from the transaction's steps
	}
	return m.members(ctx, groupID)
}

// RemoveMember takes a person out of a group, refusing to remove the last
// active administrator so someone can always manage access.
func (m *Module) RemoveMember(ctx context.Context, groupID, userID string) error {
	if _, err := m.must(ctx, kernel.RemoveUserFromGroup, group(groupID)); err != nil {
		return err
	}
	if err := m.groupExists(ctx, groupID); err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		u, err := m.st.UserByID(ctx, userID)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if !slices.Contains(u.Roles, groupID) {
			return api.ErrNotFound
		}
		now := u
		now.Roles = slices.DeleteFunc(slices.Clone(u.Roles), func(r string) bool { return r == groupID })
		if err := m.keepAnAdministrator(ctx, u, now); err != nil {
			return err
		}
		if err := m.st.RemoveMember(ctx, groupID, userID); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventMemberRemoved.Draft(group(groupID), api.Membership{Group: groupID, User: userID}))
	})
}
