package sdk

import (
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

func TestUnitGroupsAndProviders(t *testing.T) {
	var got []string
	c := clientFor(t, recorder(&got, func(*http.Request) bool { return false }), WithToken("op"))
	ctx := t.Context()
	group := operator.GroupInput{Name: "Facilities"}
	provider := operator.ProviderInput{Name: "Entra", ClientId: "cid"}
	const providerBody = `{"clientId":"cid","name":"Entra"}`
	runSteps(t, &got, []step{
		{func() error { _, err := c.Me(ctx); return err }, "GET /api/v1/me"},
		{func() error { _, err := c.MyTokens(ctx); return err }, "GET /api/v1/me/tokens"},
		{func() error { _, err := c.CreateMyToken(ctx, api.PersonalTokenRequest{Name: "ci"}); return err },
			`POST /api/v1/me/tokens {"name":"ci"}`},
		{func() error { return c.RevokeMyToken(ctx, "tok_1") }, "DELETE /api/v1/me/tokens/tok_1"},
		{func() error { _, err := c.Users(ctx, nil); return err }, "GET /operator/v1/users"},
		{func() error { _, err := c.InviteUser(ctx, operator.UserInvitation{Email: "a@example.com"}); return err },
			`POST /operator/v1/users {"email":"a@example.com","name":""}`},
		{func() error { _, err := c.User(ctx, "usr_1"); return err }, "GET /operator/v1/users/usr_1"},
		{func() error { _, err := c.UpdateUser(ctx, "usr_1", 2, operator.UserUpdate{}); return err },
			"PATCH /operator/v1/users/usr_1?basedOn=2 {}"},
		{func() error { _, err := c.ResetUserPassword(ctx, "usr_1"); return err }, "POST /operator/v1/users/usr_1/password-reset"},
		{func() error { _, err := c.Groups(ctx); return err }, "GET /operator/v1/groups"},
		{func() error { _, err := c.GroupMembers(ctx, "grp_1"); return err }, "GET /operator/v1/groups/grp_1/members"},
		{func() error { _, err := c.AddGroupMembers(ctx, "grp_1", "usr_1"); return err },
			`POST /operator/v1/groups/grp_1/members {"userIds":["usr_1"]}`},
		{func() error { return c.RemoveGroupMember(ctx, "grp_1", "usr_1") }, "DELETE /operator/v1/groups/grp_1/members/usr_1"},
		{func() error { _, err := c.ApplicationTokens(ctx); return err }, "GET /operator/v1/application-tokens"},
		{func() error {
			_, err := c.CreateApplicationToken(ctx, operator.ApplicationTokenRequest{Name: "ci"})
			return err
		}, `POST /operator/v1/application-tokens {"name":"ci"}`},
		{func() error { return c.RevokeApplicationToken(ctx, "tok_1") }, "DELETE /operator/v1/application-tokens/tok_1"},
		{func() error { _, err := c.CreateGroup(ctx, group); return err }, `POST /operator/v1/groups {"name":"Facilities"}`},
		{func() error { _, err := c.UpdateGroup(ctx, "grp_1", 2, group); return err }, `PUT /operator/v1/groups/grp_1?basedOn=2 {"name":"Facilities"}`},
		{func() error { return c.DeleteGroup(ctx, "grp_1", 3) }, "DELETE /operator/v1/groups/grp_1?basedOn=3"},
		{func() error { _, err := c.IdentityProviders(ctx); return err }, "GET /operator/v1/identity-providers"},
		{func() error { _, err := c.CreateIdentityProvider(ctx, provider); return err }, "POST /operator/v1/identity-providers " + providerBody},
		{func() error { _, err := c.IdentityProvider(ctx, "idp_1"); return err }, "GET /operator/v1/identity-providers/idp_1"},
		{func() error { _, err := c.UpdateIdentityProvider(ctx, "idp_1", 4, provider); return err },
			"PUT /operator/v1/identity-providers/idp_1?basedOn=4 " + providerBody},
		{func() error { return c.DeleteIdentityProvider(ctx, "idp_1", 5) }, "DELETE /operator/v1/identity-providers/idp_1?basedOn=5"},
		{func() error { _, err := c.CheckIdentityProvider(ctx, "idp_1"); return err }, "POST /operator/v1/identity-providers/idp_1/check"},
		{func() error { _, err := c.Setup(ctx); return err }, "GET /api/v1/setup"},
		{func() error {
			_, err := c.SetUp(ctx, api.SetupRequest{Code: "c", Email: "a@example.com", Name: "A", Password: "p"})
			return err
		}, `POST /api/v1/setup {"code":"c","email":"a@example.com","name":"A","password":"p"}`},
		{func() error { _, err := c.AcceptInvitation(ctx, api.AcceptRequest{Code: "c", Password: "p"}); return err },
			`POST /api/v1/invitations/accept {"code":"c","password":"p"}`},
		{func() error { _, err := c.SignInOptions(ctx); return err }, "GET /api/v1/sign-in-options"},
	})
	var problem *Problem
	if err := c.DeleteGroup(ctx, "fail", 1); !errors.As(err, &problem) || problem.Status != http.StatusNotFound {
		t.Fatalf("%v", err)
	}
}

func TestUnitBrandingAssets(t *testing.T) {
	var got []string
	c := clientFor(t, recorder(&got, func(*http.Request) bool { return false }))
	ctx := t.Context()
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	runSteps(t, &got, []step{
		{func() error { return drained(c.GetBrandingAsset(ctx, sha)) }, "GET /api/v1/branding/assets/" + sha},
		{func() error { return drained(c.GetBrandingFavicon(ctx)) }, "GET /api/v1/branding/favicon"},
	})
}

func drained(resp *http.Response, err error) error {
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close() //nolint:wrapcheck // test helper
}
