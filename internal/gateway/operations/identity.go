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

// ListRoles is every role and every capability.
func (s *Server) ListRoles(ctx context.Context, _ operator.ListRolesRequestObject) (operator.ListRolesResponseObject, error) {
	out, err := admin[operator.RoleList](ctx, s, false, func(struct{}) (any, error) {
		roles, err := s.Identity.Roles(ctx)
		caps := make([]map[string]string, len(idapi.Capabilities))
		for i, c := range idapi.Capabilities {
			caps[i] = map[string]string{"id": string(c), "description": c.Describe()}
		}
		return map[string]any{"roles": roles, "capabilities": caps}, err //nolint:wrapcheck // admin answers it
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
		for _, c := range in.Capabilities {
			t.Capabilities = append(t.Capabilities, idapi.Capability(c))
		}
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

// ListRoleAssignments is who holds which role, where and when.
func (s *Server) ListRoleAssignments(
	ctx context.Context,
	req operator.ListRoleAssignmentsRequestObject,
) (operator.ListRoleAssignmentsResponseObject, error) {
	out, err := admin[operator.RoleAssignmentList](ctx, s, false, func(struct{}) (any, error) {
		q := idapi.AssignmentQuery{}
		if p := req.Params.PrincipalType; p != nil {
			q.PrincipalType = *p
		}
		if p := req.Params.PrincipalId; p != nil {
			q.PrincipalID = *p
		}
		if p := req.Params.RoleId; p != nil {
			q.RoleID = *p
		}
		as, err := s.Identity.Assignments(ctx, q)
		return map[string]any{"assignments": as}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListRoleAssignments200JSONResponse(out), err
}

// CreateRoleAssignment gives a role at a place.
func (s *Server) CreateRoleAssignment(
	ctx context.Context,
	_ operator.CreateRoleAssignmentRequestObject,
) (operator.CreateRoleAssignmentResponseObject, error) {
	out, err := admin[operator.RoleAssignment](ctx, s, true, func(in idapi.AssignmentInput) (any, error) {
		return s.Identity.CreateAssignment(ctx, in)
	})
	return operator.CreateRoleAssignment201JSONResponse(out), err
}

// DeleteRoleAssignment removes a role assignment.
func (s *Server) DeleteRoleAssignment(
	ctx context.Context,
	req operator.DeleteRoleAssignmentRequestObject,
) (operator.DeleteRoleAssignmentResponseObject, error) {
	_, err := admin[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Identity.DeleteAssignment(ctx, req.AssignmentId)
	})
	return operator.DeleteRoleAssignment204Response{}, err
}

// ListGroups is the groups a role can be assigned to.
func (s *Server) ListGroups(ctx context.Context, _ operator.ListGroupsRequestObject) (operator.ListGroupsResponseObject, error) {
	out, err := admin[operator.GroupList](ctx, s, false, func(struct{}) (any, error) {
		gs, err := s.Identity.Groups(ctx)
		return map[string]any{"groups": gs}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListGroups200JSONResponse(out), err
}

// CheckAccess decides for someone else, with the reasons.
func (s *Server) CheckAccess(ctx context.Context, _ operator.CheckAccessRequestObject) (operator.CheckAccessResponseObject, error) {
	out, err := admin[operator.AccessDecision](ctx, s, true, func(in idapi.CheckInput) (any, error) {
		return s.Identity.Check(ctx, in)
	})
	return operator.CheckAccess200JSONResponse(out), err
}
