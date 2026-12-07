package operations

import (
	"context"
	"net/http"
	"time"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

func (s *Server) identity() error {
	if s.Identity == nil {
		return &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "People are not managed here."}
	}
	return nil
}

// identityFailure says what went wrong in the operator's terms.
func identityFailure(err error) error {
	return httpkit.Failure(err, httpkit.Words{ //nolint:wrapcheck // the public problem itself
		NotFound: "There is no such record.", Unavailable: "People and sign-in are temporarily unavailable.",
	})
}

// admin runs fn after checking identity is served, decoding the body into
// In when it has one, and converts its result into Out.
func admin[Out, In any](ctx context.Context, s *Server, body bool, fn func(In) (any, error)) (Out, error) {
	var zero Out
	if err := s.identity(); err != nil {
		return zero, err
	}
	var in In
	if body {
		if err := decodeStrict(ctx, &in); err != nil {
			return zero, err
		}
	}
	v, err := fn(in)
	if err != nil {
		return zero, identityFailure(err)
	}
	return as[Out](v)
}

// ListUsers is a page of people.
func (s *Server) ListUsers(ctx context.Context, req operator.ListUsersRequestObject) (operator.ListUsersResponseObject, error) {
	out, err := admin[operator.UserPage](ctx, s, false, func(struct{}) (any, error) {
		q := idapi.UserQuery{}
		p := req.Params
		if p.Q != nil {
			q.Text = *p.Q
		}
		if p.Status != nil {
			q.Status = idapi.Status(*p.Status)
		}
		if p.Start != nil {
			q.Start = *p.Start
		}
		if p.Count != nil {
			q.Count = *p.Count
		}
		return s.Identity.Users(ctx, q)
	})
	return operator.ListUsers200JSONResponse(out), err
}

// InviteUser adds a person and returns their invitation code.
func (s *Server) InviteUser(ctx context.Context, _ operator.InviteUserRequestObject) (operator.InviteUserResponseObject, error) {
	out, err := admin[operator.InvitedUser](ctx, s, true, func(in idapi.UserInput) (any, error) {
		u, code, err := s.Identity.Invite(ctx, in)
		return map[string]any{"user": u, "invitation": code}, err //nolint:wrapcheck // admin answers it
	})
	return operator.InviteUser201JSONResponse(out), err
}

// GetUser is one person.
func (s *Server) GetUser(ctx context.Context, req operator.GetUserRequestObject) (operator.GetUserResponseObject, error) {
	out, err := admin[operator.User](ctx, s, false, func(struct{}) (any, error) {
		return s.Identity.User(ctx, req.UserId)
	})
	return operator.GetUser200JSONResponse(out), err
}

// UpdateUser renames, enables, disables or re-roles a person.
func (s *Server) UpdateUser(ctx context.Context, req operator.UpdateUserRequestObject) (operator.UpdateUserResponseObject, error) {
	out, err := admin[operator.User](ctx, s, true, func(in idapi.UserUpdate) (any, error) {
		return s.Identity.UpdateUser(ctx, req.UserId, req.Params.BasedOn, in)
	})
	return operator.UpdateUser200JSONResponse(out), err
}

// ResetUserPassword returns a code the person chooses a new password with.
func (s *Server) ResetUserPassword(
	ctx context.Context,
	req operator.ResetUserPasswordRequestObject,
) (operator.ResetUserPasswordResponseObject, error) {
	out, err := admin[operator.OneTimeCode](ctx, s, false, func(struct{}) (any, error) {
		return s.Identity.ResetPassword(ctx, req.UserId)
	})
	return operator.ResetUserPassword200JSONResponse(out), err
}

// ListRoles is every group, with its member count and attached policies.
func (s *Server) ListRoles(ctx context.Context, _ operator.ListRolesRequestObject) (operator.ListRolesResponseObject, error) {
	out, err := admin[operator.RoleList](ctx, s, false, func(struct{}) (any, error) {
		roles, err := s.Identity.Roles(ctx)
		return map[string]any{"roles": roles}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListRoles200JSONResponse(out), err
}

// CreateRole adds a custom role.
func (s *Server) CreateRole(ctx context.Context, _ operator.CreateRoleRequestObject) (operator.CreateRoleResponseObject, error) {
	out, err := admin[operator.Role](ctx, s, true, func(in idapi.RoleInput) (any, error) {
		return s.Identity.CreateRole(ctx, in)
	})
	return operator.CreateRole201JSONResponse(out), err
}

// UpdateRole changes a custom role.
func (s *Server) UpdateRole(ctx context.Context, req operator.UpdateRoleRequestObject) (operator.UpdateRoleResponseObject, error) {
	out, err := admin[operator.Role](ctx, s, true, func(in idapi.RoleInput) (any, error) {
		return s.Identity.UpdateRole(ctx, req.RoleId, req.Params.BasedOn, in)
	})
	return operator.UpdateRole200JSONResponse(out), err
}

// DeleteRole deletes a custom role.
func (s *Server) DeleteRole(ctx context.Context, req operator.DeleteRoleRequestObject) (operator.DeleteRoleResponseObject, error) {
	_, err := admin[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Identity.DeleteRole(ctx, req.RoleId, req.Params.BasedOn)
	})
	return operator.DeleteRole204Response{}, err
}

// ListGroupMembers is a group's people.
func (s *Server) ListGroupMembers(
	ctx context.Context,
	req operator.ListGroupMembersRequestObject,
) (operator.ListGroupMembersResponseObject, error) {
	out, err := admin[operator.GroupMemberList](ctx, s, false, func(struct{}) (any, error) {
		ms, err := s.Identity.Members(ctx, req.GroupId)
		return map[string]any{"members": ms}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListGroupMembers200JSONResponse(out), err
}

// AddGroupMembers puts people in a group.
func (s *Server) AddGroupMembers(
	ctx context.Context,
	req operator.AddGroupMembersRequestObject,
) (operator.AddGroupMembersResponseObject, error) {
	out, err := admin[operator.GroupMemberList](ctx, s, true, func(in operator.GroupMembersInput) (any, error) {
		ms, err := s.Identity.AddMembers(ctx, req.GroupId, in.UserIds)
		return map[string]any{"members": ms}, err //nolint:wrapcheck // admin answers it
	})
	return operator.AddGroupMembers200JSONResponse(out), err
}

// RemoveGroupMember takes a person out of a group.
func (s *Server) RemoveGroupMember(
	ctx context.Context,
	req operator.RemoveGroupMemberRequestObject,
) (operator.RemoveGroupMemberResponseObject, error) {
	_, err := admin[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Identity.RemoveMember(ctx, req.GroupId, req.UserId)
	})
	return operator.RemoveGroupMember204Response{}, err
}

func settingsOf(in idapi.Settings) operator.AccessSettings {
	return operator.AccessSettings{
		AnonymousViewing:   in.AnonymousViewing,
		SessionIdleMinutes: int(in.SessionIdle / time.Minute),
		SessionMaxHours:    int(in.SessionMax / time.Hour),
		LocalSignIn:        in.LocalSignIn,
		Version:            in.Version,
	}
}

// GetAccessSettings is the sign-in rules.
func (s *Server) GetAccessSettings(
	ctx context.Context,
	_ operator.GetAccessSettingsRequestObject,
) (operator.GetAccessSettingsResponseObject, error) {
	if err := s.identity(); err != nil {
		return nil, err
	}
	set, err := s.Identity.Settings(ctx)
	if err != nil {
		return nil, identityFailure(err)
	}
	return operator.GetAccessSettings200JSONResponse(settingsOf(set)), nil
}

// UpdateAccessSettings changes the sign-in rules.
func (s *Server) UpdateAccessSettings(
	ctx context.Context,
	req operator.UpdateAccessSettingsRequestObject,
) (operator.UpdateAccessSettingsResponseObject, error) {
	if err := s.identity(); err != nil {
		return nil, err
	}
	var in operator.AccessSettingsInput
	if err := decodeStrict(ctx, &in); err != nil {
		return nil, err
	}
	// Left out, password sign-in stays as it is, so a client that doesn't
	// know the setting can't turn it on or off by accident.
	local := in.LocalSignIn
	if local == nil {
		current, err := s.Identity.Settings(ctx)
		if err != nil {
			return nil, identityFailure(err)
		}
		local = &current.LocalSignIn
	}
	set, err := s.Identity.UpdateSettings(ctx, req.Params.BasedOn, idapi.Settings{
		AnonymousViewing: in.AnonymousViewing,
		SessionIdle:      time.Duration(in.SessionIdleMinutes) * time.Minute,
		SessionMax:       time.Duration(in.SessionMaxHours) * time.Hour,
		LocalSignIn:      *local,
	})
	if err != nil {
		return nil, identityFailure(err)
	}
	return operator.UpdateAccessSettings200JSONResponse(settingsOf(set)), nil
}

// ListApplicationTokens lists the application tokens.
func (s *Server) ListApplicationTokens(
	ctx context.Context,
	_ operator.ListApplicationTokensRequestObject,
) (operator.ListApplicationTokensResponseObject, error) {
	out, err := admin[operator.TokenList](ctx, s, false, func(struct{}) (any, error) {
		ts, err := s.Identity.ApplicationTokens(ctx)
		return map[string]any{"tokens": ts}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListApplicationTokens200JSONResponse(out), err
}

// CreateApplicationToken issues an application token.
func (s *Server) CreateApplicationToken(
	ctx context.Context,
	_ operator.CreateApplicationTokenRequestObject,
) (operator.CreateApplicationTokenResponseObject, error) {
	out, err := admin[operator.IssuedToken](ctx, s, true, func(in operator.ApplicationTokenRequest) (any, error) {
		t := idapi.TokenInput{Name: in.Name}
		if in.ExpiresInDays != nil {
			t.ExpiresIn = time.Duration(*in.ExpiresInDays) * 24 * time.Hour
		}
		return s.Identity.CreateApplicationToken(ctx, t)
	})
	return operator.CreateApplicationToken201JSONResponse(out), err
}

// RevokeApplicationToken revokes an application token.
func (s *Server) RevokeApplicationToken(
	ctx context.Context,
	req operator.RevokeApplicationTokenRequestObject,
) (operator.RevokeApplicationTokenResponseObject, error) {
	_, err := admin[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Identity.RevokeApplicationToken(ctx, req.TokenId)
	})
	return operator.RevokeApplicationToken204Response{}, err
}

// GetAudit is the latest changes to identity.
func (s *Server) GetAudit(ctx context.Context, req operator.GetAuditRequestObject) (operator.GetAuditResponseObject, error) {
	out, err := admin[operator.AuditTrail](ctx, s, false, func(struct{}) (any, error) {
		limit := 0
		if req.Params.Limit != nil {
			limit = *req.Params.Limit
		}
		entries, err := s.Identity.Audit(ctx, limit)
		return map[string]any{"entries": entries}, err //nolint:wrapcheck // admin answers it
	})
	return operator.GetAudit200JSONResponse(out), err
}
