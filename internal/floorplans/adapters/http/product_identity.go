package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

func (p productServer) identity() (idapi.Service, *productResponse) {
	if p.server.Identity == nil {
		r := productProblem(http.StatusNotFound, "Sign-in is not served here.")
		return nil, &r
	}
	return p.server.Identity, nil
}

// identityFailure answers an identity error with the status it means.
func (p productServer) identityFailure(err error) productResponse {
	var locked *idapi.LockedError
	var invalid *idapi.InvalidError
	var conflict *idapi.ConflictError
	switch {
	case errors.As(err, &locked):
		r := productProblem(http.StatusTooManyRequests,
			"Too many wrong passwords. Try again after "+locked.Until.UTC().Format(time.RFC3339)+".")
		r.headers = map[string]string{"Retry-After": strconv.Itoa(max(1, int(time.Until(locked.Until).Seconds())))}
		return r
	case errors.As(err, &invalid):
		return productProblem(http.StatusUnprocessableEntity, strings.Join(invalid.Problems, "; "))
	case errors.As(err, &conflict):
		return productProblem(http.StatusConflict, conflict.Detail)
	case errors.Is(err, idapi.ErrLocalOff):
		return productProblem(http.StatusForbidden, "Password sign-in is turned off here. Use single sign-on instead.")
	case errors.Is(err, idapi.ErrUnauthenticated):
		return productProblem(http.StatusUnauthorized, "Sign in first.")
	case errors.Is(err, idapi.ErrForbidden):
		return productProblem(http.StatusForbidden, "You don't have permission to do that.")
	case errors.Is(err, idapi.ErrNotFound):
		return productProblem(http.StatusNotFound, "Resource not found.")
	case errors.Is(err, idapi.ErrSetupDone):
		return productProblem(http.StatusNotFound, "This installation is already set up.")
	case errors.Is(err, idapi.ErrStale), errors.Is(err, idapi.ErrConflict):
		return productProblem(http.StatusConflict, "It has changed since it was read.")
	}
	p.server.log().Error("identity unavailable", "err", err)
	return productProblem(http.StatusServiceUnavailable, "Sign-in is temporarily unavailable.")
}

func meOf(pr idapi.Principal, roles []string) transport.Me {
	caps := make([]transport.MeCapabilities, len(pr.Capabilities))
	for i, c := range pr.Capabilities {
		caps[i] = transport.MeCapabilities(c)
	}
	somewhere := make([]transport.MeSomewhere, len(pr.Somewhere))
	for i, c := range pr.Somewhere {
		somewhere[i] = transport.MeSomewhere(c)
	}
	me := transport.Me{
		Id: pr.ID, Kind: transport.MeKind(pr.Kind), Name: pr.Name, Capabilities: caps, Roles: roles, Somewhere: &somewhere,
	}
	if pr.Email != "" {
		me.Email = &pr.Email
	}
	if me.Roles == nil {
		me.Roles = []string{}
	}
	return me
}

// signedIn answers with who is now signed in, and the cookie that keeps
// them so.
func signedIn(ctx context.Context, status int, s idapi.Session, roles []string) productResponse {
	r := productJSON(status, meOf(s.Principal, roles))
	r.headers = map[string]string{"Set-Cookie": idapi.SessionCookie(ctx, s)}
	return r
}

// GetSignInOptions lists the ways the sign-in page offers.
func (p productServer) GetSignInOptions(
	ctx context.Context,
	_ transport.GetSignInOptionsRequestObject,
) (transport.GetSignInOptionsResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	opts, err := id.SignInOptions(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	out := transport.SignInOptions{LocalSignIn: opts.LocalSignIn, Providers: []transport.SignInProvider{}}
	for _, b := range opts.Providers {
		out.Providers = append(out.Providers, transport.SignInProvider{
			Id: b.ID, Name: b.Name, StartUrl: idapi.SSOStartPath + url.PathEscape(b.ID),
		})
	}
	return productJSON(http.StatusOK, out), nil
}

// GetSetup says whether the first administrator is still to be made.
func (p productServer) GetSetup(ctx context.Context, _ transport.GetSetupRequestObject) (transport.GetSetupResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	needed, err := id.SetupNeeded(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	out := transport.SetupState{Needed: needed}
	if needed && p.server.SetupCodeFile != "" {
		out.CodeFile = &p.server.SetupCodeFile
	}
	return productJSON(http.StatusOK, out), nil
}

// SetUp creates the first administrator and signs them in.
func (p productServer) SetUp(ctx context.Context, req transport.SetUpRequestObject) (transport.SetUpResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	b := req.Body
	s, err := id.Setup(ctx, idapi.SetupInput{Code: b.Code, Name: b.Name, Email: b.Email, Password: b.Password})
	if err != nil {
		return p.identityFailure(err), nil
	}
	return signedIn(ctx, http.StatusCreated, s, []string{idapi.RoleAdministrator}), nil
}

// SignIn checks an email and password and signs the browser in.
func (p productServer) SignIn(ctx context.Context, req transport.SignInRequestObject) (transport.SignInResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	s, err := id.SignIn(ctx, idapi.Credentials{Email: req.Body.Email, Password: req.Body.Password})
	if errors.Is(err, idapi.ErrUnauthenticated) {
		return productProblem(http.StatusUnauthorized, "The email or password is not right."), nil
	}
	if err != nil {
		return p.identityFailure(err), nil
	}
	return p.withRoles(ctx, http.StatusOK, s), nil
}

// withRoles answers with a new session and the person's roles.
func (p productServer) withRoles(ctx context.Context, status int, s idapi.Session) productResponse {
	_, roles, err := p.server.Identity.Me(idapi.WithPrincipal(ctx, s.Principal))
	if err != nil {
		return p.identityFailure(err)
	}
	return signedIn(ctx, status, s, roles)
}

// SignOut ends the browser's session, if it has one, and clears its cookie.
func (p productServer) SignOut(ctx context.Context, _ transport.SignOutRequestObject) (transport.SignOutResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	if secret := idapi.SessionSecretFrom(ctx); secret != "" {
		if err := id.SignOut(ctx, secret); err != nil {
			return p.identityFailure(err), nil
		}
	}
	cleared := idapi.ClearedCookie(ctx)
	return transport.SignOut204Response{Headers: transport.SignOut204ResponseHeaders{SetCookie: &cleared}}, nil
}

// AcceptInvitation sets a password with an invitation or reset code.
func (p productServer) AcceptInvitation(
	ctx context.Context,
	req transport.AcceptInvitationRequestObject,
) (transport.AcceptInvitationResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	in := idapi.AcceptInput{Code: req.Body.Code, Password: req.Body.Password}
	if req.Body.Name != nil {
		in.Name = *req.Body.Name
	}
	s, err := id.Accept(ctx, in)
	if err != nil {
		return p.identityFailure(err), nil
	}
	return p.withRoles(ctx, http.StatusOK, s), nil
}

// GetMe is who is signed in.
func (p productServer) GetMe(ctx context.Context, _ transport.GetMeRequestObject) (transport.GetMeResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	pr, roles, err := id.Me(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	return productJSON(http.StatusOK, meOf(pr, roles)), nil
}

// GetMyAccess is what the principal may do to each place and plan it
// reaches, so the pages hide what would be refused. Plans are checked one by
// one with their status, as their routes will be, so a draft's owner sees
// they may edit it and an approved plan's owner sees they may not.
func (p productServer) GetMyAccess(ctx context.Context, _ transport.GetMyAccessRequestObject) (transport.GetMyAccessResponseObject, error) {
	access := p.server.Access
	if access == nil {
		return productProblem(http.StatusNotFound, "Resource not found."), nil
	}
	objects, err := access.MyAccess(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	ch, err := access.For(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	owners, err := access.Owners(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	entries, err := p.server.Store.List()
	if err != nil {
		return p.failure(err), nil
	}
	// Plans are answered from the catalogue alone: one the graph names but
	// the catalogue no longer has is not offered.
	for obj := range objects {
		if strings.HasPrefix(obj, idapi.TypePlan+":") {
			delete(objects, obj)
		}
	}
	shownOwners := map[string]string{}
	for _, e := range entries {
		obj := planObject(e.ID)
		caps := []idapi.Capability{}
		for _, c := range []idapi.Capability{idapi.PlansView, idapi.PlansEdit, idapi.PlansReview} {
			if ch.Check(c, obj, attrsOf(e)).Allowed {
				caps = append(caps, c)
			}
		}
		if len(caps) > 0 {
			objects[obj] = caps
			if name, ok := owners[obj]; ok {
				shownOwners[obj] = name
			}
		}
	}
	return productJSON(http.StatusOK, map[string]any{"objects": objects, "owners": shownOwners}), nil
}

func tokenOf(t idapi.Token) transport.Token {
	out := transport.Token{
		Id: t.ID, Kind: transport.TokenKind(t.Kind), Name: t.Name, Hint: t.Hint,
		CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt,
	}
	if t.OwnerID != "" {
		out.OwnerId = &t.OwnerID
	}
	if t.Capabilities != nil {
		caps := make([]transport.TokenCapabilities, len(t.Capabilities))
		for i, c := range t.Capabilities {
			caps[i] = transport.TokenCapabilities(c)
		}
		out.Capabilities = &caps
	}
	return out
}

// ListMyTokens is the signed-in person's tokens.
func (p productServer) ListMyTokens(ctx context.Context, _ transport.ListMyTokensRequestObject) (transport.ListMyTokensResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	ts, err := id.MyTokens(ctx)
	if err != nil {
		return p.identityFailure(err), nil
	}
	out := transport.TokenList{Tokens: make([]transport.Token, len(ts))}
	for i, t := range ts {
		out.Tokens[i] = tokenOf(t)
	}
	return productJSON(http.StatusOK, out), nil
}

// CreateMyToken issues a personal token.
func (p productServer) CreateMyToken(ctx context.Context, req transport.CreateMyTokenRequestObject) (transport.CreateMyTokenResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	in := idapi.TokenInput{Name: req.Body.Name}
	if d := req.Body.ExpiresInDays; d != nil {
		in.ExpiresIn = time.Duration(*d) * 24 * time.Hour
	}
	issued, err := id.CreateMyToken(ctx, in)
	if err != nil {
		return p.identityFailure(err), nil
	}
	return productJSON(http.StatusCreated, transport.IssuedToken{Token: tokenOf(issued.Token), Secret: issued.Secret}), nil
}

// RevokeMyToken revokes one of the signed-in person's tokens.
func (p productServer) RevokeMyToken(ctx context.Context, req transport.RevokeMyTokenRequestObject) (transport.RevokeMyTokenResponseObject, error) {
	id, problem := p.identity()
	if problem != nil {
		return *problem, nil
	}
	if err := id.RevokeMyToken(ctx, req.TokenId); err != nil {
		return p.identityFailure(err), nil
	}
	return transport.RevokeMyToken204Response{}, nil
}
