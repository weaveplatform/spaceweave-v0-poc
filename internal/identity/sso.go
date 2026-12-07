package identity

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
)

// OIDC is how the module reaches an OpenID Connect provider.
type OIDC interface {
	// AuthURL is the provider's authorization endpoint with a request for
	// a code: S256 PKCE from verifier, state and nonce.
	AuthURL(ctx context.Context, c OIDCClient, state, nonce, verifier string) (string, error)
	// Exchange redeems code at the token endpoint and returns the claims
	// of the ID token it answers, once its signature, issuer, audience,
	// expiry and nonce check out.
	Exchange(ctx context.Context, c OIDCClient, code, verifier, nonce string) (map[string]any, error)
	// Discover reads the issuer's discovery document and checks it.
	Discover(ctx context.Context, issuer string) error
}

// Directory is how the module reads a Google person's groups, which
// Google's ID token never carries.
type Directory interface {
	// Groups are the email addresses of the groups email is directly in,
	// read with key, a service account's JSON key, or with the server's
	// own Google credentials when key is empty.
	Groups(ctx context.Context, key, email string) ([]string, error)
	// Check reads with key once, so an administrator learns of a key
	// without the role it needs before anyone signs in.
	Check(ctx context.Context, key string) error
}

// OIDCClient is this server as a provider knows it.
type OIDCClient struct {
	Issuer, ClientID, ClientSecret, RedirectURI string
	Scopes                                      []string
}

func clientOf(p store.ProviderRecord, redirect string) OIDCClient {
	return OIDCClient{
		Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: p.ClientSecret, RedirectURI: redirect, Scopes: p.Scopes,
	}
}

// SignInOptions are the ways the sign-in page offers.
func (m *Module) SignInOptions(ctx context.Context) (api.SignInOptions, error) {
	set, err := m.settings(ctx)
	if err != nil {
		return api.SignInOptions{}, err
	}
	out := api.SignInOptions{LocalSignIn: set.LocalSignIn, Providers: []api.ProviderButton{}}
	if m.oidc == nil {
		return out, nil
	}
	ps, err := m.st.Providers(ctx)
	if err != nil {
		return out, err //nolint:wrapcheck // the store names it
	}
	for _, p := range ps {
		if p.Enabled {
			out.Providers = append(out.Providers, api.ProviderButton{ID: p.ID, Name: p.Name})
		}
	}
	return out, nil
}

// enabled is a provider people may sign in through now.
func (m *Module) enabled(ctx context.Context, id string) (store.ProviderRecord, error) {
	p, err := m.st.Provider(ctx, id)
	if errors.Is(err, api.ErrNotFound) || err == nil && (!p.Enabled || m.oidc == nil) {
		return p, &api.SSOError{Reason: api.SSOUnavailable, Detail: "no enabled provider " + id}
	}
	return p, err //nolint:wrapcheck // the store names it
}

// StartSSO begins signing in through a provider.
func (m *Module) StartSSO(ctx context.Context, providerID, redirectURI, next string) (api.SSOStart, error) {
	p, err := m.enabled(ctx, providerID)
	if err != nil {
		return api.SSOStart{}, err
	}
	secret, err := core.NewSecret(m.random, core.PrefixSSO)
	if err != nil {
		return api.SSOStart{}, err //nolint:wrapcheck // names the random source
	}
	state, err := core.NewSecret(m.random, "")
	if err != nil {
		return api.SSOStart{}, err //nolint:wrapcheck // names the random source
	}
	nonce, err := core.NewSecret(m.random, "")
	if err != nil {
		return api.SSOStart{}, err //nolint:wrapcheck // names the random source
	}
	verifier, err := core.NewVerifier(m.random)
	if err != nil {
		return api.SSOStart{}, err //nolint:wrapcheck // names the random source
	}
	to, err := m.oidc.AuthURL(ctx, clientOf(p, redirectURI), state, nonce, verifier)
	if err != nil {
		m.log.Warn("single sign-on can't start", "provider", p.ID, "err", err)
		return api.SSOStart{}, &api.SSOError{Reason: api.SSOFailed, Detail: err.Error()}
	}
	now := m.clock()
	if err := m.st.CreateAttempt(ctx, store.AttemptRecord{
		Digest: core.Digest(secret), ProviderID: p.ID, State: state, Nonce: nonce, Verifier: verifier,
		Redirect: redirectURI, Next: core.SafeNext(next), CreatedAt: now,
	}); err != nil {
		return api.SSOStart{}, err //nolint:wrapcheck // the store names it
	}
	return api.SSOStart{RedirectTo: to, Secret: secret, ExpiresAt: now.Add(core.SSOFor)}, nil
}

// FinishSSO checks a provider's answer and signs the person in. Every
// refusal is recorded in the audit log with its detail, which the browser
// never sees, so an administrator can tell why someone couldn't sign in.
func (m *Module) FinishSSO(ctx context.Context, in api.SSOReturn) (api.Session, string, error) {
	provider := "unknown"
	s, next, err := m.finishSSO(ctx, in, &provider)
	var refused *api.SSOError
	if errors.As(err, &refused) {
		if aerr := m.audit(ctx, "sso:"+provider, "sso.refused", "provider:"+provider,
			refused.Reason+": "+refused.Detail); aerr != nil {
			m.log.Warn("single sign-on refusal not recorded", "err", aerr)
		}
	}
	return s, next, err
}

func (m *Module) finishSSO(ctx context.Context, in api.SSOReturn, provider *string) (api.Session, string, error) {
	expired := &api.SSOError{Reason: api.SSOExpired, Detail: "no such sign-in in progress"}
	if !strings.HasPrefix(in.Secret, core.PrefixSSO) {
		return api.Session{}, "", expired
	}
	a, err := m.st.TakeAttempt(ctx, core.Digest(in.Secret))
	switch {
	case errors.Is(err, api.ErrNotFound):
		return api.Session{}, "", expired
	case err != nil:
		return api.Session{}, "", err //nolint:wrapcheck // the store names it
	}
	*provider = a.ProviderID
	if !m.clock().Before(a.CreatedAt.Add(core.SSOFor)) {
		return api.Session{}, "", &api.SSOError{Reason: api.SSOExpired, Detail: "the sign-in took too long"}
	}
	// The state ties the provider's answer to this browser's attempt, so
	// someone else's code can't be fed to it.
	if subtle.ConstantTimeCompare([]byte(in.State), []byte(a.State)) != 1 {
		return api.Session{}, "", &api.SSOError{Reason: api.SSOExpired, Detail: "the state does not match"}
	}
	p, err := m.enabled(ctx, a.ProviderID)
	if err != nil {
		return api.Session{}, "", err
	}
	if in.Error != "" {
		return api.Session{}, "", &api.SSOError{Reason: api.SSODenied, Detail: "the provider answered " + in.Error}
	}
	if in.Code == "" {
		return api.Session{}, "", &api.SSOError{Reason: api.SSOFailed, Detail: "the provider sent no code"}
	}
	// The provider is asked outside any transaction: a slow provider must
	// not hold the database.
	claims, err := m.oidc.Exchange(ctx, clientOf(p, a.Redirect), in.Code, a.Verifier, a.Nonce)
	if err != nil {
		return api.Session{}, "", &api.SSOError{Reason: api.SSOFailed, Detail: err.Error()}
	}
	who, reason := core.ReadClaims(claims, p.Provider)
	if reason != "" {
		return api.Session{}, "", &api.SSOError{Reason: reason, Detail: "email " + who.Email + ", subject " + who.Subject}
	}
	if p.Vendor == api.VendorGoogle && p.GoogleGroups {
		who = m.googleGroups(ctx, p, who)
	}
	roles, err := m.roles(ctx)
	if err != nil {
		return api.Session{}, "", err
	}
	var out api.Session
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		u, err := m.federated(ctx, p, who)
		if err != nil {
			return err
		}
		if u, err = m.syncFederated(ctx, p, who, u, roles); err != nil {
			return err
		}
		out, err = m.newSession(ctx, u)
		return err
	})
	return out, a.Next, err //nolint:wrapcheck // from the transaction's steps
}

// googleGroups reads who's groups from Google, also outside any
// transaction. When Google can't be read, roles stay as they were: a
// directory outage must not take everyone's roles away, nor stop them
// signing in.
func (m *Module) googleGroups(ctx context.Context, p store.ProviderRecord, who core.Federated) core.Federated {
	if m.dir == nil {
		who.Unknown = "this server can't reach Google's directory"
		return who
	}
	groups, err := m.dir.Groups(ctx, p.DirectoryKey, who.Email)
	if err != nil {
		m.log.Warn("google groups not read", "provider", p.ID, "err", err)
		who.Unknown = err.Error()
		return who
	}
	who.Groups = groups
	return who
}

// federated is the account who signs in to: the one their subject is
// linked to; else, when the provider may, the one with their email,
// which is then linked; else, when the provider may, a new one.
func (m *Module) federated(ctx context.Context, p store.ProviderRecord, who core.Federated) (store.UserRecord, error) {
	id, err := m.st.LinkedUser(ctx, p.ID, who.Subject)
	if err == nil {
		return m.st.UserByID(ctx, id) //nolint:wrapcheck // the store names it
	}
	if !errors.Is(err, api.ErrNotFound) {
		return store.UserRecord{}, err //nolint:wrapcheck // the store names it
	}
	now := m.clock()
	u, err := m.st.UserByEmail(ctx, who.Email)
	switch {
	case err == nil:
		// A second subject of the same provider with this email is a
		// different person at the provider, whatever the address says.
		linked, err := m.st.LinkedTo(ctx, p.ID, u.ID)
		if err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
		if !p.LinkByEmail || linked {
			return u, &api.SSOError{Reason: api.SSOTaken, Detail: who.Email + " is an account this provider may not sign in to"}
		}
		if err := m.st.Link(ctx, p.ID, who.Subject, u.ID, now); err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
		return u, m.audit(ctx, "sso:"+p.ID, "sso.link", "user:"+u.ID, p.Name+" subject "+who.Subject)
	case !errors.Is(err, api.ErrNotFound):
		return u, err //nolint:wrapcheck // the store names it
	case !p.CreateUsers:
		return u, &api.SSOError{Reason: api.SSONoAccount, Detail: who.Email + " has no account here"}
	}
	if id, err = m.id("usr_"); err != nil {
		return u, err
	}
	u = store.UserRecord{User: api.User{
		ID: id, Email: who.Email, Name: who.Name, Status: api.StatusActive, Source: api.SourceOIDC, Roles: []string{},
	}}
	if err := m.st.CreateUser(ctx, u, now); err != nil {
		return u, err //nolint:wrapcheck // the store names it
	}
	if err := m.st.Link(ctx, p.ID, who.Subject, id, now); err != nil {
		return u, err //nolint:wrapcheck // the store names it
	}
	return u, m.audit(ctx, "sso:"+p.ID, "user.create", "user:"+id, who.Email+" from "+p.Name)
}

// syncFederated brings an account up to date with what the provider says
// at sign-in: an invited person becomes active, a person the provider
// created takes its name, and roles follow the groups.
func (m *Module) syncFederated(
	ctx context.Context, p store.ProviderRecord, who core.Federated, u store.UserRecord, roles []api.Role,
) (store.UserRecord, error) {
	if u.Status == api.StatusDisabled {
		return u, &api.SSOError{Reason: api.SSODisabled, Detail: u.Email + " is disabled"}
	}
	was := u
	if u.Status == api.StatusInvited {
		u.Status = api.StatusActive
	}
	if u.Source == api.SourceOIDC {
		u.Name = who.Name
	}
	if u.Status != was.Status || u.Name != was.Name {
		if _, err := m.st.SaveUser(ctx, u, was.Version, m.clock()); err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
	}
	give := []string{}
	for _, r := range core.RolesFor(p.Provider, who.Groups) {
		if slices.ContainsFunc(roles, func(role api.Role) bool { return role.ID == r }) {
			give = append(give, r)
		}
	}
	// Leaving a group never takes away the last administrator: someone
	// must still be able to fix the mapping.
	if slices.Contains(u.Roles, api.RoleAdministrator) && !slices.Contains(give, api.RoleAdministrator) {
		n, err := m.st.HoldersOf(ctx, api.RoleAdministrator)
		if err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
		if n <= 1 {
			give = append(give, api.RoleAdministrator)
		}
	}
	// Without the groups claim the groups are unknown, not empty: roles
	// stay as they were rather than all going.
	changed := false
	if !who.Overage && who.Unknown == "" {
		var err error
		if changed, err = m.st.SyncRoles(ctx, u.ID, give); err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
		// Each provider group is also a group relationships can name, so
		// an administrator gives "london-facilities" a site once and the
		// provider keeps its members.
		groups := []string{}
		for _, name := range who.Groups {
			if id, ok := core.GroupID(name); ok && !slices.Contains(groups, id) {
				groups = append(groups, id)
			}
		}
		joined, err := m.st.SyncGroups(ctx, u.ID, groups, m.clock())
		if err != nil {
			return u, err //nolint:wrapcheck // the store names it
		}
		changed = changed || joined
	}
	var err error
	if u, err = m.st.UserByID(ctx, u.ID); err != nil {
		return u, err //nolint:wrapcheck // the store names it
	}
	detail := "through " + p.Name
	if changed {
		detail += "; roles now " + strings.Join(u.Roles, ", ")
	}
	switch {
	case who.Overage:
		detail += "; roles unchanged: the provider left out the groups claim, as there were too many groups"
	case who.Unknown != "":
		detail += "; roles unchanged: the groups couldn't be read: " + who.Unknown
	}
	return u, m.audit(ctx, "user:"+u.ID, "sso.sign-in", "user:"+u.ID, detail)
}
