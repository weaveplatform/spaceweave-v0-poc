package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func user(id string) kernel.SRN  { return kernel.IdentitySRN(kernel.ResUser, id) }
func group(id string) kernel.SRN { return kernel.IdentitySRN(kernel.ResGroup, id) }
func token(id string) kernel.SRN { return kernel.IdentitySRN(kernel.ResToken, id) }

// Users is a page of people.
func (m *Module) Users(ctx context.Context, q api.UserQuery) (api.UserPage, error) {
	if _, err := m.must(ctx, kernel.ListUsers, user("*")); err != nil {
		return api.UserPage{}, err
	}
	q.Count = kernel.Clamp(q.Count, 50, 200)
	q.Start = max(q.Start, 0)
	if q.Status != "" && !slices.Contains(api.Statuses, q.Status) {
		return api.UserPage{}, invalid([]string{fmt.Sprintf("status must be one of %v", api.Statuses)})
	}
	users, total, err := m.st.Users(ctx, q)
	return api.UserPage{Users: users, Total: total}, err //nolint:wrapcheck // the store names it
}

// User is one person.
func (m *Module) User(ctx context.Context, id string) (api.User, error) {
	if _, err := m.must(ctx, kernel.GetUser, user(id)); err != nil {
		return api.User{}, err
	}
	u, err := m.st.UserByID(ctx, id)
	return u.User, err //nolint:wrapcheck // the store names it
}

// Invite adds a person who chooses their password with the returned code.
func (m *Module) Invite(ctx context.Context, in api.UserInput) (api.User, api.Code, error) {
	p, err := m.must(ctx, kernel.CreateUser, user("*"))
	if err != nil {
		return api.User{}, api.Code{}, err
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return api.User{}, api.Code{}, err
	}
	if err := invalid(core.CheckUser(in, roles)); err != nil {
		return api.User{}, api.Code{}, err
	}
	id, err := m.id("usr_")
	if err != nil {
		return api.User{}, api.Code{}, err
	}
	u := store.UserRecord{User: api.User{
		ID: id, Email: core.Email(in.Email), Name: in.Name,
		Status: api.StatusInvited, Source: api.SourceLocal, Roles: slices.Clone(in.Roles),
	}}
	if u.Roles == nil {
		u.Roles = []string{}
	}
	var code api.Code
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreateUser(ctx, u, m.clock()); err != nil {
			if errors.Is(err, api.ErrConflict) {
				return &api.ConflictError{Kind: api.ErrConflict, Detail: "someone already has the email " + u.Email}
			}
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.SetRoles(ctx, id, u.Roles); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if code, err = m.code(ctx, store.CodeInvite, id); err != nil {
			return err
		}
		return m.audit(ctx, p.Actor(), "user.invite", "user:"+id, u.Email+" as "+strings.Join(u.Roles, ", "))
	})
	if err != nil {
		return api.User{}, api.Code{}, err //nolint:wrapcheck // from the transaction's steps
	}
	created, err := m.st.UserByID(ctx, id)
	return created.User, code, err //nolint:wrapcheck // the store names it
}

func (m *Module) code(ctx context.Context, purpose, userID string) (api.Code, error) {
	code, err := core.NewCode(m.random)
	if err != nil {
		return api.Code{}, err //nolint:wrapcheck // names the random source
	}
	now := m.clock()
	life := core.InviteFor
	if purpose == store.CodeReset {
		life = core.ResetFor
	}
	expires := now.Add(life)
	err = m.st.ReplaceCodes(ctx, store.CodeRecord{
		Digest: core.Digest(code), Purpose: purpose, UserID: userID, CreatedAt: now, ExpiresAt: &expires,
	})
	return api.Code{Code: code, ExpiresAt: expires}, err //nolint:wrapcheck // the store names it
}

// UpdateUser changes a person's name, status or roles.
func (m *Module) UpdateUser(ctx context.Context, id string, basedOn int, in api.UserUpdate) (api.User, error) {
	p, err := m.must(ctx, kernel.UpdateUser, user(id))
	if err != nil {
		return api.User{}, err
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return api.User{}, err
	}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		u, err := m.st.UserByID(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if u.Version != basedOn {
			return api.ErrStale
		}
		was := u
		var problems []string
		if in.Name != nil {
			u.Name = *in.Name
			problems = append(problems, core.CheckUser(api.UserInput{Name: u.Name, Email: "a@b.co"}, nil)...)
		}
		if in.Roles != nil {
			u.Roles = slices.Clone(*in.Roles)
			problems = append(problems, core.CheckRoles(u.Roles, roles)...)
		}
		if in.Status != nil {
			switch *in.Status {
			case api.StatusDisabled:
			case api.StatusActive:
				if u.PasswordHash == "" {
					problems = append(problems, "they haven't accepted their invitation yet")
				}
			default:
				problems = append(problems, "status can be changed to active or disabled")
			}
			if *in.Status != u.Status {
				u.Status = *in.Status
			}
		}
		if err := invalid(problems); err != nil {
			return err
		}
		if err := m.keepAnAdministrator(ctx, was, u); err != nil {
			return err
		}
		if _, err := m.st.SaveUser(ctx, u, basedOn, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if in.Roles != nil {
			if err := m.st.SetRoles(ctx, id, u.Roles); err != nil {
				return err //nolint:wrapcheck // the store names it
			}
		}
		if u.Status == api.StatusDisabled && was.Status != api.StatusDisabled {
			if err := m.st.EndSessions(ctx, id); err != nil {
				return err //nolint:wrapcheck // the store names it
			}
		}
		return m.audit(ctx, p.Actor(), "user.update", "user:"+id, changes(was, u))
	})
	if err != nil {
		return api.User{}, err //nolint:wrapcheck // from the transaction's steps
	}
	return m.User(ctx, id)
}

func changes(was, now store.UserRecord) string {
	var c []string
	if was.Name != now.Name {
		c = append(c, "name")
	}
	if was.Status != now.Status {
		c = append(c, "status "+string(was.Status)+" → "+string(now.Status))
	}
	if !slices.Equal(was.Roles, now.Roles) {
		c = append(c, "roles "+strings.Join(now.Roles, ", "))
	}
	return strings.Join(c, "; ")
}

// keepAnAdministrator refuses a change that would leave nobody able to
// manage people: the last active administrator losing the role or being
// disabled.
func (m *Module) keepAnAdministrator(ctx context.Context, was, now store.UserRecord) error {
	wasAdmin := was.Status == api.StatusActive && slices.Contains(was.Roles, api.RoleAdministrator)
	isAdmin := now.Status == api.StatusActive && slices.Contains(now.Roles, api.RoleAdministrator)
	if !wasAdmin || isAdmin {
		return nil
	}
	n, err := m.st.HoldersOf(ctx, api.RoleAdministrator)
	if err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	if n <= 1 {
		return &api.ConflictError{Kind: api.ErrConflict, Detail: "this is the last active administrator; make someone else one first"}
	}
	return nil
}

// ResetPassword returns a code the person chooses a new password with, and
// ends their sessions so whoever knew the old one is signed out.
func (m *Module) ResetPassword(ctx context.Context, id string) (api.Code, error) {
	p, err := m.must(ctx, kernel.ResetUserPassword, user(id))
	if err != nil {
		return api.Code{}, err
	}
	var code api.Code
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		u, err := m.st.UserByID(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		purpose := store.CodeReset
		switch u.Status {
		case api.StatusDisabled:
			return &api.ConflictError{Kind: api.ErrConflict, Detail: "enable them first"}
		case api.StatusInvited:
			purpose = store.CodeInvite // a fresh invitation
		}
		if code, err = m.code(ctx, purpose, id); err != nil {
			return err
		}
		if err := m.st.EndSessions(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "user."+purpose, "user:"+id, "")
	})
	return code, err //nolint:wrapcheck // from the transaction's steps
}

// Recover gives an administrator a reset code without signing in: the way
// back in for whoever runs the server, when every administrator has lost
// their password. The caller must be the server's operator, not a request.
func (m *Module) Recover(ctx context.Context, email string) (api.Code, error) {
	var code api.Code
	err := m.st.Tx(ctx, func(ctx context.Context) error {
		u, err := m.st.UserByEmail(ctx, core.Email(email))
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if !slices.Contains(u.Roles, api.RoleAdministrator) {
			return &api.ConflictError{Kind: api.ErrConflict, Detail: email + " is not an administrator"}
		}
		if u.Status == api.StatusDisabled {
			basedOn := u.Version
			u.Status = api.StatusInvited
			if u.PasswordHash != "" {
				u.Status = api.StatusActive
			}
			if _, err := m.st.SaveUser(ctx, u, basedOn, m.clock()); err != nil {
				return err //nolint:wrapcheck // the store names it
			}
		}
		if code, err = m.code(ctx, store.CodeReset, u.ID); err != nil {
			return err
		}
		if err := m.st.EndSessions(ctx, u.ID); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, "operator", "user.recover", "user:"+u.ID, "")
	})
	return code, err //nolint:wrapcheck // from the transaction's steps
}

// Roles is the built-in roles, then the custom ones by name.
func (m *Module) Roles(ctx context.Context) ([]api.Role, error) {
	if _, err := m.must(ctx, kernel.ListGroups, group("*")); err != nil {
		return nil, err
	}
	return m.roles(ctx)
}

func (m *Module) customRole(ctx context.Context, id string) (api.Role, []api.Role, error) {
	all, err := m.roles(ctx)
	if err != nil {
		return api.Role{}, nil, err
	}
	i := slices.IndexFunc(all, func(r api.Role) bool { return r.ID == id })
	switch {
	case i < 0:
		return api.Role{}, nil, api.ErrNotFound
	case all[i].BuiltIn:
		return api.Role{}, nil, &api.ConflictError{Kind: api.ErrConflict, Detail: "built-in roles can't be changed"}
	}
	// Copy the role out before Delete shifts the rest down over it.
	role := all[i]
	return role, slices.Delete(all, i, i+1), nil
}

// CreateRole adds a custom role.
func (m *Module) CreateRole(ctx context.Context, in api.RoleInput) (api.Role, error) {
	p, err := m.must(ctx, kernel.CreateGroup, group("*"))
	if err != nil {
		return api.Role{}, err
	}
	all, err := m.roles(ctx)
	if err != nil {
		return api.Role{}, err
	}
	if err := invalid(core.CheckRole(in, all)); err != nil {
		return api.Role{}, err
	}
	id := core.Slug(in.Name)
	for n := 2; slices.ContainsFunc(all, func(r api.Role) bool { return r.ID == id }); n++ {
		id = core.Slug(in.Name) + "-" + strconv.Itoa(n)
	}
	r := api.Role{ID: id, Name: in.Name, Description: in.Description, Capabilities: in.Capabilities, Version: 1}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreateRole(ctx, r, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "role.create", "role:"+id, capList(r.Capabilities))
	})
	return r, err //nolint:wrapcheck // from the transaction's steps
}

func capList(cs []api.Capability) string {
	s := make([]string, len(cs))
	for i, c := range cs {
		s[i] = string(c)
	}
	return strings.Join(s, ", ")
}

// UpdateRole changes a custom role.
func (m *Module) UpdateRole(ctx context.Context, id string, basedOn int, in api.RoleInput) (api.Role, error) {
	p, err := m.must(ctx, kernel.UpdateGroup, group(id))
	if err != nil {
		return api.Role{}, err
	}
	r, others, err := m.customRole(ctx, id)
	if err != nil {
		return api.Role{}, err
	}
	if err := invalid(core.CheckRole(in, others)); err != nil {
		return api.Role{}, err
	}
	r.Name, r.Description, r.Capabilities = in.Name, in.Description, in.Capabilities
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.SaveRole(ctx, r, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "role.update", "role:"+id, capList(r.Capabilities))
	})
	r.Version = basedOn + 1
	return r, err //nolint:wrapcheck // from the transaction's steps
}

// DeleteRole removes a custom role from everyone who held it.
func (m *Module) DeleteRole(ctx context.Context, id string, basedOn int) error {
	p, err := m.must(ctx, kernel.DeleteGroup, group(id))
	if err != nil {
		return err
	}
	if _, _, err := m.customRole(ctx, id); err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		using, err := m.providersUsing(ctx, id)
		if err != nil {
			return err
		}
		if len(using) > 0 {
			return &api.ConflictError{
				Kind:   api.ErrConflict,
				Detail: "single sign-on gives this role (" + strings.Join(using, ", ") + "); change that first",
			}
		}
		if err := m.st.DeleteRole(ctx, id, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		// Its policies go with it: a dead attachment would keep its policy
		// from being deleted, and come back to a later group of the same id.
		if err := m.st.ForgetPrincipal(ctx, api.PrincipalRef{Type: api.PrincipalGroup, ID: id}); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "role.delete", "role:"+id, "")
	})
}

// Settings are the sign-in rules.
func (m *Module) Settings(ctx context.Context) (api.Settings, error) {
	if _, err := m.must(ctx, kernel.GetAccessSettings, kernel.SettingsSRN); err != nil {
		return api.Settings{}, err
	}
	return m.settings(ctx)
}

// UpdateSettings changes the sign-in rules.
func (m *Module) UpdateSettings(ctx context.Context, basedOn int, in api.Settings) (api.Settings, error) {
	p, err := m.must(ctx, kernel.UpdateAccessSettings, kernel.SettingsSRN)
	if err != nil {
		return api.Settings{}, err
	}
	if err := invalid(core.CheckSettings(in)); err != nil {
		return api.Settings{}, err
	}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if !in.LocalSignIn {
			opts, err := m.SignInOptions(ctx)
			if err != nil {
				return err
			}
			if len(opts.Providers) == 0 {
				return &api.ConflictError{
					Kind:   api.ErrConflict,
					Detail: "turn on a single sign-on provider before turning password sign-in off",
				}
			}
		}
		v, err := m.st.SaveSettings(ctx, in, basedOn)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		in.Version = v
		return m.audit(ctx, p.Actor(), "settings.update", "settings",
			fmt.Sprintf("anonymous viewing %v; password sign-in %v; sessions %s idle, %s in all",
				in.AnonymousViewing, in.LocalSignIn, in.SessionIdle, in.SessionMax))
	})
	return in, err //nolint:wrapcheck // from the transaction's steps
}

// ApplicationTokens lists the application tokens.
func (m *Module) ApplicationTokens(ctx context.Context) ([]api.Token, error) {
	if _, err := m.must(ctx, kernel.ListAppTokens, token("*")); err != nil {
		return nil, err
	}
	return m.st.Tokens(ctx, api.TokenApplication, "") //nolint:wrapcheck // the store names it
}

// CreateApplicationToken issues a token that acts as itself, with the
// capabilities given.
func (m *Module) CreateApplicationToken(ctx context.Context, in api.TokenInput) (api.Issued, error) {
	if _, err := m.must(ctx, kernel.CreateAppToken, token("*")); err != nil {
		return api.Issued{}, err
	}
	return m.issue(ctx, api.TokenApplication, "", in)
}

// RevokeApplicationToken revokes an application token; it stops working at
// once.
func (m *Module) RevokeApplicationToken(ctx context.Context, id string) error {
	p, err := m.must(ctx, kernel.RevokeAppToken, token(id))
	if err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		if err := m.st.DeleteToken(ctx, id, api.TokenApplication, ""); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.ForgetPrincipal(ctx, api.PrincipalRef{Type: api.PrincipalToken, ID: id}); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.audit(ctx, p.Actor(), "token.revoke", "token:"+id, "")
	})
}

// Audit is the latest changes to identity.
func (m *Module) Audit(ctx context.Context, limit int) ([]api.AuditEntry, error) {
	if _, err := m.must(ctx, kernel.GetAuditLog, kernel.SettingsSRN); err != nil {
		return nil, err
	}
	return m.st.AuditTrail(ctx, kernel.Clamp(limit, 100, 500)) //nolint:wrapcheck // the store names it
}
