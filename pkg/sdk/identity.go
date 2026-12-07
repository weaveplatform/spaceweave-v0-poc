package sdk

import (
	"context"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// Me is who the client's token belongs to and what it may do.
func (c *Client) Me(ctx context.Context) (*api.Me, error) {
	return decoded[api.Me](c.API.GetMe(ctx))
}

// MyTokens is the personal tokens of the person the client's token
// belongs to.
func (c *Client) MyTokens(ctx context.Context) (*api.TokenList, error) {
	return decoded[api.TokenList](c.API.ListMyTokens(ctx))
}

// CreateMyToken issues a personal token. Its Secret is returned only now.
func (c *Client) CreateMyToken(ctx context.Context, in api.PersonalTokenRequest) (*api.IssuedToken, error) {
	return decoded[api.IssuedToken](c.API.CreateMyToken(ctx,
		&api.CreateMyTokenParams{XSpaceweave: api.CreateMyTokenParamsXSpaceweaveN1}, in))
}

// RevokeMyToken revokes one of the person's own tokens; it stops working
// at once.
func (c *Client) RevokeMyToken(ctx context.Context, id string) error {
	return closed(checked(c.API.RevokeMyToken(ctx, id,
		&api.RevokeMyTokenParams{XSpaceweave: api.RevokeMyTokenParamsXSpaceweaveN1})))
}

// Users is a page of the people who may sign in.
func (c *Client) Users(ctx context.Context, params *operator.ListUsersParams) (*operator.UserPage, error) {
	return decoded[operator.UserPage](c.Operator.ListUsers(ctx, params))
}

// InviteUser adds a person; they choose a password with the returned
// invitation code.
func (c *Client) InviteUser(ctx context.Context, in operator.UserInvitation) (*operator.InvitedUser, error) {
	return decoded[operator.InvitedUser](c.Operator.InviteUser(ctx, in))
}

// User is one person; its Version is the basedOn a change to it names.
func (c *Client) User(ctx context.Context, id string) (*operator.User, error) {
	return decoded[operator.User](c.Operator.GetUser(ctx, id))
}

// UpdateUser renames, enables, disables or re-roles a person.
func (c *Client) UpdateUser(ctx context.Context, id string, basedOn int, in operator.UserUpdate) (*operator.User, error) {
	return decoded[operator.User](c.Operator.UpdateUser(ctx, id, &operator.UpdateUserParams{BasedOn: basedOn}, in))
}

// ResetUserPassword returns a one-time code the person sets a new password
// with.
func (c *Client) ResetUserPassword(ctx context.Context, id string) (*operator.OneTimeCode, error) {
	return decoded[operator.OneTimeCode](c.Operator.ResetUserPassword(ctx, id))
}

// Roles is every user group, with its member count and attached policies.
func (c *Client) Roles(ctx context.Context) (*operator.RoleList, error) {
	return decoded[operator.RoleList](c.Operator.ListRoles(ctx))
}

// GroupMembers lists a group's people.
func (c *Client) GroupMembers(ctx context.Context, groupID string) (*operator.GroupMemberList, error) {
	return decoded[operator.GroupMemberList](c.Operator.ListGroupMembers(ctx, groupID))
}

// AddGroupMembers puts people in a group and returns its members.
func (c *Client) AddGroupMembers(ctx context.Context, groupID string, userIDs ...string) (*operator.GroupMemberList, error) {
	return decoded[operator.GroupMemberList](c.Operator.AddGroupMembers(ctx, groupID, operator.GroupMembersInput{UserIds: userIDs}))
}

// RemoveGroupMember takes a person out of a group.
func (c *Client) RemoveGroupMember(ctx context.Context, groupID, userID string) error {
	return closed(checked(c.Operator.RemoveGroupMember(ctx, groupID, userID)))
}

// ApplicationTokens lists the application tokens.
func (c *Client) ApplicationTokens(ctx context.Context) (*operator.TokenList, error) {
	return decoded[operator.TokenList](c.Operator.ListApplicationTokens(ctx))
}

// CreateApplicationToken issues a token that acts as itself, with the
// policies attached to it. Its Secret is returned only now.
func (c *Client) CreateApplicationToken(ctx context.Context, in operator.ApplicationTokenRequest) (*operator.IssuedToken, error) {
	return decoded[operator.IssuedToken](c.Operator.CreateApplicationToken(ctx, in))
}

// RevokeApplicationToken revokes an application token.
func (c *Client) RevokeApplicationToken(ctx context.Context, id string) error {
	return closed(checked(c.Operator.RevokeApplicationToken(ctx, id)))
}
