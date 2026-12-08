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

// Groups is every user group, with its member count and attached policies.
func (c *Client) Groups(ctx context.Context) (*operator.GroupList, error) {
	return decoded[operator.GroupList](c.Operator.ListGroups(ctx))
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

// CreateGroup adds a custom group.
func (c *Client) CreateGroup(ctx context.Context, in operator.GroupInput) (*operator.Group, error) {
	return decoded[operator.Group](c.Operator.CreateGroup(ctx, in))
}

// UpdateGroup renames or redescribes a custom group; a built-in group is
// refused with 409.
func (c *Client) UpdateGroup(ctx context.Context, groupID string, basedOn int, in operator.GroupInput) (*operator.Group, error) {
	return decoded[operator.Group](c.Operator.UpdateGroup(ctx, groupID, &operator.UpdateGroupParams{BasedOn: basedOn}, in))
}

// DeleteGroup deletes a custom group and takes it from everyone in it.
func (c *Client) DeleteGroup(ctx context.Context, groupID string, basedOn int) error {
	return closed(checked(c.Operator.DeleteGroup(ctx, groupID, &operator.DeleteGroupParams{BasedOn: basedOn})))
}

// IdentityProviders is the single sign-on providers, by name.
func (c *Client) IdentityProviders(ctx context.Context) (*operator.ProviderList, error) {
	return decoded[operator.ProviderList](c.Operator.ListIdentityProviders(ctx))
}

// CreateIdentityProvider adds an OpenID Connect provider.
func (c *Client) CreateIdentityProvider(ctx context.Context, in operator.ProviderInput) (*operator.Provider, error) {
	return decoded[operator.Provider](c.Operator.CreateIdentityProvider(ctx, in))
}

// IdentityProvider is one provider; its Version is the basedOn a change to
// it names.
func (c *Client) IdentityProvider(ctx context.Context, providerID string) (*operator.Provider, error) {
	return decoded[operator.Provider](c.Operator.GetIdentityProvider(ctx, providerID))
}

// UpdateIdentityProvider changes a provider. Turning off the only way
// people can sign in is refused with 409.
func (c *Client) UpdateIdentityProvider(
	ctx context.Context, providerID string, basedOn int, in operator.ProviderInput,
) (*operator.Provider, error) {
	return decoded[operator.Provider](c.Operator.UpdateIdentityProvider(ctx, providerID,
		&operator.UpdateIdentityProviderParams{BasedOn: basedOn}, in))
}

// DeleteIdentityProvider removes a provider; people who signed in through
// it keep their accounts.
func (c *Client) DeleteIdentityProvider(ctx context.Context, providerID string, basedOn int) error {
	return closed(checked(c.Operator.DeleteIdentityProvider(ctx, providerID,
		&operator.DeleteIdentityProviderParams{BasedOn: basedOn})))
}

// CheckIdentityProvider reads the provider's discovery document, to find a
// wrong issuer before anyone signs in.
func (c *Client) CheckIdentityProvider(ctx context.Context, providerID string) (*operator.ProviderCheck, error) {
	return decoded[operator.ProviderCheck](c.Operator.CheckIdentityProvider(ctx, providerID))
}

// Setup says whether the installation still needs its first administrator.
// It needs no token.
func (c *Client) Setup(ctx context.Context) (*api.SetupState, error) {
	return decoded[api.SetupState](c.API.GetSetup(ctx))
}

// SetUp creates the first administrator with the setup code the server
// wrote when it started, so an installation can be provisioned by script.
// The server also sets a browser session cookie, which this client keeps
// only if its HTTP client has a cookie jar; issue a token with
// CreateMyToken to go on as the new administrator.
func (c *Client) SetUp(ctx context.Context, in api.SetupRequest) (*api.Me, error) {
	return decoded[api.Me](c.API.SetUp(ctx, &api.SetUpParams{XSpaceweave: api.SetUpParamsXSpaceweaveN1}, in))
}

// AcceptInvitation chooses a password with an invitation or reset code.
// As with SetUp, the session cookie the server sets is kept only by an
// HTTP client with a cookie jar.
func (c *Client) AcceptInvitation(ctx context.Context, in api.AcceptRequest) (*api.Me, error) {
	return decoded[api.Me](c.API.AcceptInvitation(ctx,
		&api.AcceptInvitationParams{XSpaceweave: api.AcceptInvitationParamsXSpaceweaveN1}, in))
}

// SignInOptions is the ways the sign-in page offers: a password, and each
// enabled single sign-on provider. It needs no token.
//
// Signing in and out (POST and DELETE /api/v1/session) have no wrapper:
// they only set and clear a browser's session cookie, and an SDK client
// authenticates with a personal or application token instead.
func (c *Client) SignInOptions(ctx context.Context) (*api.SignInOptions, error) {
	return decoded[api.SignInOptions](c.API.GetSignInOptions(ctx))
}
