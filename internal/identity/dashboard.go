package identity

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type directoryRules struct {
	list, read, create kernel.Action
	manage             []kernel.Action
}

var dashboardDirectoryRules = map[kernel.ResourceType]directoryRules{
	kernel.ResUser: {
		list: kernel.ListUsers, read: kernel.GetUser, create: kernel.CreateUser,
		manage: []kernel.Action{kernel.UpdateUser, kernel.ResetUserPassword},
	},
	kernel.ResGroup: {
		list: kernel.ListGroups, read: kernel.GetGroup, create: kernel.CreateGroup,
		manage: []kernel.Action{kernel.UpdateGroup, kernel.DeleteGroup, kernel.AddUserToGroup, kernel.RemoveUserFromGroup},
	},
	kernel.ResPolicy: {
		list: kernel.ListPolicies, read: kernel.GetPolicy, create: kernel.CreatePolicy,
		manage: []kernel.Action{
			kernel.DeletePolicy, kernel.CreatePolicyVersion, kernel.SetDefaultPolicyVer, kernel.DeletePolicyVersion, kernel.AttachPolicy, kernel.DetachPolicy,
		},
	},
}

type directoryCandidate struct {
	api.DashboardEntry
	srn kernel.SRN
}

func (m *Module) DashboardEntries(ctx context.Context, kind kernel.ResourceType) (api.DashboardEntries, error) {
	rules, ok := dashboardDirectoryRules[kind]
	if !ok {
		return api.DashboardEntries{}, fmt.Errorf("dashboard directory kind %s: %w", kind, kernel.ErrInvalid)
	}
	auth, ok := kernel.AuthorizerFrom(ctx)
	if !ok {
		return api.DashboardEntries{}, kernel.ErrForbidden
	}
	collection := kernel.IdentitySRN(kind, "*")
	create, err := directoryAllowed(ctx, auth, collection, rules.create)
	if err != nil {
		return api.DashboardEntries{}, err
	}
	broadRead, err := rules.canRead(ctx, auth, collection)
	if err != nil {
		return api.DashboardEntries{}, err
	}
	broadManage, err := directoryAllowed(ctx, auth, collection, rules.manage...)
	if err != nil {
		return api.DashboardEntries{}, err
	}
	out := api.DashboardEntries{Eligible: broadRead && (create || broadManage)}
	rows, err := m.directoryCandidates(ctx, kind)
	if err != nil {
		out.Unavailable = err
		return out, nil
	}
	for _, row := range rows {
		read, err := rules.canRead(ctx, auth, row.srn)
		if err != nil {
			return api.DashboardEntries{}, err
		}
		if !read {
			continue
		}
		manage, err := directoryAllowed(ctx, auth, row.srn, rules.manage...)
		if err != nil {
			return api.DashboardEntries{}, err
		}
		if create || manage {
			out.Eligible = true
			out.Rows = append(out.Rows, row.DashboardEntry)
		}
	}
	return out, nil
}

func (rules directoryRules) canRead(ctx context.Context, auth kernel.Authorizer, srn kernel.SRN) (bool, error) {
	read, err := directoryAllowed(ctx, auth, srn, rules.read)
	if err != nil || !read {
		return false, err
	}
	return directoryAllowed(ctx, auth, srn, rules.list)
}

func directoryAllowed(ctx context.Context, auth kernel.Authorizer, srn kernel.SRN, actions ...kernel.Action) (bool, error) {
	for _, action := range actions {
		decision, err := auth.Authorize(ctx, action, srn)
		if err != nil {
			return false, fmt.Errorf("dashboard directory authorization: %w", err)
		}
		if decision.Allowed() {
			return true, nil
		}
	}
	return false, nil
}

func (m *Module) directoryCandidates(ctx context.Context, kind kernel.ResourceType) ([]directoryCandidate, error) {
	switch kind {
	case kernel.ResUser:
		people, err := m.st.DashboardPeople(ctx)
		if err != nil {
			return nil, fmt.Errorf("dashboard people: %w", err)
		}
		out := make([]directoryCandidate, 0, len(people))
		for _, person := range people {
			out = append(out, directoryCandidate{DashboardEntry: person, srn: user(person.ID)})
		}
		return out, nil
	case kernel.ResGroup:
		groups, err := m.roles(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]directoryCandidate, 0, len(groups))
		for _, g := range groups {
			out = append(out, directoryCandidate{DashboardEntry: api.DashboardEntry{ID: g.ID, Name: g.Name}, srn: group(g.ID)})
		}
		return out, nil
	default:
		policies, err := m.st.Policies(ctx)
		if err != nil {
			return nil, fmt.Errorf("dashboard policies: %w", err)
		}
		out := make([]directoryCandidate, 0, len(policies)+len(policy.ManagedPolicies))
		for _, p := range policies {
			out = append(out, directoryCandidate{DashboardEntry: api.DashboardEntry{ID: p.ID, Name: p.ID}, srn: customerSRN(p.ID)})
		}
		for _, p := range policy.ManagedPolicies {
			out = append(out, directoryCandidate{DashboardEntry: api.DashboardEntry{ID: p.Name, Name: p.Name}, srn: p.SRN()})
		}
		return out, nil
	}
}
