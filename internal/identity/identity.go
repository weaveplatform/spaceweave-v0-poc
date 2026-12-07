// Package identity is the Identity module: people, their roles and
// sessions, the tokens tools use, and the one-time codes that claim a fresh
// installation, invite people and reset passwords (ADR 0026).
package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Hasher hashes and checks passwords.
type Hasher interface {
	Hash(password string) (string, error)
	// Verify reports whether password matches hash, taking as long for an
	// empty hash as for a real one.
	Verify(hash, password string) (bool, error)
}

// Deps are what the module is built from.
type Deps struct {
	Store  *store.Store
	Hasher Hasher
	// OIDC reaches OpenID Connect providers; without it nobody can sign
	// in through one.
	OIDC OIDC
	// Directory reads Google people's groups; without it a Google
	// provider that reads groups leaves roles as they are.
	Directory Directory
	// Events records what changes. It must write to the store's database,
	// so each event commits with its change; without it nothing is
	// recorded.
	Events kernel.Publisher
	// Now and Random default to the clock and crypto/rand.
	Now    func() time.Time
	Random io.Reader
	Log    *slog.Logger
}

// Module implements api.Service and api.Admin.
type Module struct {
	st     *store.Store
	hasher Hasher
	oidc   OIDC
	dir    Directory
	now    func() time.Time
	random io.Reader
	log    *slog.Logger
	places PlaceSource
	events kernel.Publisher

	accessMu sync.Mutex
	accessed map[string]time.Time
}

var (
	_ api.Service = (*Module)(nil)
	_ api.Admin   = (*Module)(nil)
	_ api.IAM     = (*Module)(nil)
)

// New builds the module; it does no I/O.
// ErrDeps is New without a store or a hasher.
var ErrDeps = errors.New("identity: a store and a hasher are required")

func New(d Deps) (*Module, error) {
	if d.Store == nil || d.Hasher == nil {
		return nil, ErrDeps
	}
	m := &Module{
		st: d.Store, hasher: d.Hasher, oidc: d.OIDC, dir: d.Directory, now: d.Now, random: d.Random, log: d.Log,
		events: d.Events, accessed: map[string]time.Time{},
	}
	if m.events == nil {
		m.events = kernel.Discard
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.random == nil {
		m.random = rand.Reader
	}
	if m.log == nil {
		m.log = slog.New(slog.DiscardHandler)
	}
	return m, nil
}

func (m *Module) clock() time.Time { return m.now().UTC().Truncate(time.Millisecond) }

func (m *Module) id(prefix string) (string, error) {
	s, err := core.NewSecret(m.random, "")
	if err != nil {
		return "", err //nolint:wrapcheck // names the random source
	}
	return prefix + s[:16], nil
}

func invalid(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return &api.InvalidError{Kind: api.ErrInvalid, Problems: problems}
}

func (m *Module) settings(ctx context.Context) (api.Settings, error) {
	s, ok, err := m.st.Settings(ctx)
	if err != nil {
		return s, err //nolint:wrapcheck // the store names it
	}
	if !ok {
		s = core.DefaultSettings()
	}
	return s, nil
}

func (m *Module) roles(ctx context.Context) ([]api.Role, error) {
	custom, err := m.st.Roles(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	return append(core.BuiltInRoles(), custom...), nil
}

// principal is what an active person may do now: the policies of their
// own and of their groups, read on every request so a change applies at
// once.
func (m *Module) principal(ctx context.Context, u store.UserRecord, via api.Via) (api.Principal, error) {
	groups, err := m.st.RolesOf(ctx, u.ID)
	if err != nil {
		return api.Principal{}, err //nolint:wrapcheck // the store names it
	}
	ps, err := m.heldPolicies(ctx, api.PrincipalRef{Type: api.PrincipalUser, ID: u.ID}, groups)
	if err != nil {
		return api.Principal{}, err
	}
	return withPolicies(api.Principal{ID: u.ID, Kind: api.KindUser, Name: u.Name, Email: u.Email, Via: via}, ps, groups), nil
}

// publish records events; called inside the change's transaction, they
// commit or roll back with it.
func (m *Module) publish(ctx context.Context, drafts ...kernel.Draft) error {
	return m.events.Publish(ctx, drafts...) //nolint:wrapcheck // the outbox names it
}

// as makes d an event of the person or provider acting before there is a
// principal: someone signing in or accepting an invitation.
func as(d kernel.Draft, actor, method string) kernel.Draft {
	d.Actor, d.AuthMethod = actor, method
	return d
}

// tokenName is a token's name, read before it is revoked so its event
// can keep it.
func (m *Module) tokenName(ctx context.Context, id string, kind api.TokenKind, owner string) (string, error) {
	ts, err := m.st.Tokens(ctx, kind, owner)
	if err != nil {
		return "", err //nolint:wrapcheck // the store names it
	}
	for _, t := range ts {
		if t.ID == id {
			return t.Name, nil
		}
	}
	return "", api.ErrNotFound
}

func actor(ctx context.Context) string {
	if p, ok := api.PrincipalFrom(ctx); ok {
		return p.Actor()
	}
	return "system"
}

// Session is the principal of a session cookie's secret.
func (m *Module) Session(ctx context.Context, secret string) (api.Principal, error) {
	if !strings.HasPrefix(secret, core.PrefixSession) {
		return api.Principal{}, api.ErrUnauthenticated
	}
	digest := core.Digest(secret)
	s, err := m.st.Session(ctx, digest)
	if errors.Is(err, api.ErrNotFound) {
		return api.Principal{}, api.ErrUnauthenticated
	}
	if err != nil {
		return api.Principal{}, err //nolint:wrapcheck // the store names it
	}
	set, err := m.settings(ctx)
	if err != nil {
		return api.Principal{}, err
	}
	now := m.clock()
	if !now.Before(core.SessionEnds(s.CreatedAt, s.LastUse, set)) {
		_ = m.st.DeleteSession(ctx, digest)
		return api.Principal{}, api.ErrUnauthenticated
	}
	u, err := m.st.UserByID(ctx, s.UserID)
	if err != nil || u.Status != api.StatusActive {
		return api.Principal{}, api.ErrUnauthenticated
	}
	if now.Sub(s.LastUse) >= core.TouchEvery {
		if err := m.st.TouchSession(ctx, digest, now); err != nil {
			m.log.Warn("session use not recorded", "err", err)
		}
	}
	return m.principal(ctx, u, api.ViaSession)
}

// Token is the principal a bearer token acts as.
func (m *Module) Token(ctx context.Context, secret string) (api.Principal, error) {
	kind, ok := core.TokenKindOf(secret)
	if !ok {
		return api.Principal{}, api.ErrUnauthenticated
	}
	t, err := m.st.TokenByDigest(ctx, core.Digest(secret))
	if errors.Is(err, api.ErrNotFound) || err == nil && t.Kind != kind {
		return api.Principal{}, api.ErrUnauthenticated
	}
	if err != nil {
		return api.Principal{}, err //nolint:wrapcheck // the store names it
	}
	now := m.clock()
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return api.Principal{}, api.ErrUnauthenticated
	}
	var p api.Principal
	if kind == api.TokenPersonal {
		u, err := m.st.UserByID(ctx, t.OwnerID)
		if err != nil || u.Status != api.StatusActive {
			return api.Principal{}, api.ErrUnauthenticated
		}
		if p, err = m.principal(ctx, u, api.ViaToken); err != nil {
			return p, err
		}
	} else {
		ps, err := m.heldPolicies(ctx, api.PrincipalRef{Type: api.PrincipalToken, ID: t.ID}, nil)
		if err != nil {
			return api.Principal{}, err
		}
		p = withPolicies(api.Principal{ID: t.ID, Kind: api.KindApplication, Name: t.Name, Via: api.ViaToken}, ps, []string{})
	}
	p.TokenID = t.ID
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= core.TouchEvery {
		if err := m.st.TouchToken(ctx, t.ID, now); err != nil {
			m.log.Warn("token use not recorded", "err", err)
		}
	}
	return p, nil
}

// Anonymous is the principal of a request without credentials.
func (m *Module) Anonymous(ctx context.Context) (api.Principal, error) {
	set, err := m.settings(ctx)
	if err != nil {
		return api.Principal{}, err
	}
	ps := []kernel.Policy{}
	if set.AnonymousViewing {
		view, _ := policy.ManagedNamed("ViewOnlyAccess")
		ps = append(ps, view.Policy(kernel.KindIdentity, "setting"))
	}
	return withPolicies(api.Principal{Kind: api.KindAnonymous, Via: api.ViaAnonymous}, ps, []string{}), nil
}

// SetupNeeded reports whether nobody has an account yet.
func (m *Module) SetupNeeded(ctx context.Context) (bool, error) {
	n, err := m.st.CountUsers(ctx)
	return n == 0, err //nolint:wrapcheck // the store names it
}

// SetupCode makes the code that claims a fresh installation and returns
// it, or "" once someone has. preset, when set, is used instead of a new
// random one, so an automated deployment knows it in advance. Each call
// replaces the previous code.
func (m *Module) SetupCode(ctx context.Context, preset string) (string, error) {
	needed, err := m.SetupNeeded(ctx)
	if err != nil || !needed {
		return "", err
	}
	code := core.NormaliseCode(preset)
	if preset == "" {
		if code, err = core.NewCode(m.random); err != nil {
			return "", err //nolint:wrapcheck // names the random source
		}
	} else if len(code) < 16 {
		return "", invalid([]string{"SPACEWEAVE_SETUP_CODE must be at least 16 characters"})
	}
	err = m.st.ReplaceCodes(ctx, store.CodeRecord{
		Digest: core.Digest(code), Purpose: store.CodeSetup, CreatedAt: m.clock(),
	})
	return code, err //nolint:wrapcheck // the store names it
}

// Setup creates the first administrator.
func (m *Module) Setup(ctx context.Context, in api.SetupInput) (api.Session, error) {
	if needed, err := m.SetupNeeded(ctx); err != nil || !needed {
		if err == nil {
			err = api.ErrSetupDone
		}
		return api.Session{}, err
	}
	email := core.Email(in.Email)
	problems := core.CheckUser(api.UserInput{Email: in.Email, Name: in.Name}, nil)
	problems = append(problems, core.CheckPassword(in.Password, email)...)
	if err := invalid(problems); err != nil {
		return api.Session{}, err
	}
	hash, err := m.hasher.Hash(in.Password)
	if err != nil {
		return api.Session{}, fmt.Errorf("hash: %w", err)
	}
	id, err := m.id("usr_")
	if err != nil {
		return api.Session{}, err
	}
	var out api.Session
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		c, err := m.st.TakeCode(ctx, core.Digest(core.NormaliseCode(in.Code)))
		if errors.Is(err, api.ErrNotFound) || err == nil && c.Purpose != store.CodeSetup {
			return invalid([]string{"the setup code is not right; it is in the file the server named when it started"})
		}
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		// The code is gone now, so a second setup racing this one fails
		// above; this catches a person made some other way meanwhile.
		if n, err := m.st.CountUsers(ctx); err != nil || n > 0 {
			if err == nil {
				err = api.ErrSetupDone
			}
			return err //nolint:wrapcheck // the store names it
		}
		u := store.UserRecord{User: api.User{
			ID: id, Email: email, Name: in.Name, Status: api.StatusActive,
			Source: api.SourceLocal, Roles: []string{api.RoleAdministrator},
		}, PasswordHash: hash}
		if err := m.st.CreateUser(ctx, u, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.SetRoles(ctx, id, u.Roles, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.publish(ctx, as(api.EventUserCreated.Draft(user(id), api.UserCreated{User: id, Via: "setup"}),
			"user/"+id, "setup-code")); err != nil {
			return err
		}
		out, err = m.newSession(ctx, u)
		return err
	})
	return out, err //nolint:wrapcheck // from the transaction's steps
}

func (m *Module) newSession(ctx context.Context, u store.UserRecord) (api.Session, error) {
	secret, err := core.NewSecret(m.random, core.PrefixSession)
	if err != nil {
		return api.Session{}, err //nolint:wrapcheck // names the random source
	}
	set, err := m.settings(ctx)
	if err != nil {
		return api.Session{}, err
	}
	now := m.clock()
	// Every new session is a sign-in, including setting up and accepting an
	// invitation, so People shows when each person last signed in.
	if err := m.st.RecordSignIn(ctx, u.ID, now); err != nil {
		return api.Session{}, err //nolint:wrapcheck // the store names it
	}
	if err := m.st.CreateSession(ctx, store.SessionRecord{
		Digest: core.Digest(secret), UserID: u.ID, CreatedAt: now, LastUse: now,
	}); err != nil {
		return api.Session{}, err //nolint:wrapcheck // the store names it
	}
	p, err := m.principal(ctx, u, api.ViaSession)
	return api.Session{Secret: secret, ExpiresAt: now.Add(set.SessionMax), Principal: p}, err
}

// SignIn checks a password and starts a session.
func (m *Module) SignIn(ctx context.Context, in api.Credentials) (api.Session, error) {
	if len(in.Password) > core.MaxPassword {
		return api.Session{}, api.ErrUnauthenticated
	}
	u, err := m.st.UserByEmail(ctx, core.Email(in.Email))
	if errors.Is(err, api.ErrNotFound) {
		_, _ = m.hasher.Verify("", in.Password) // as slow as a real check
		return api.Session{}, api.ErrUnauthenticated
	}
	if err != nil {
		return api.Session{}, err //nolint:wrapcheck // the store names it
	}
	now := m.clock()
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		return api.Session{}, &api.LockedError{Until: *u.LockedUntil}
	}
	ok, err := m.hasher.Verify(u.PasswordHash, in.Password)
	if err != nil {
		return api.Session{}, fmt.Errorf("check password: %w", err)
	}
	if !ok {
		var locked *time.Time
		if err := m.st.RecordFailure(ctx, u.ID, func(n int) *time.Time {
			if d := core.LockFor(n); d > 0 {
				t := now.Add(d)
				locked = &t
			}
			return locked
		}); err != nil {
			return api.Session{}, err //nolint:wrapcheck // the store names it
		}
		if locked != nil {
			return api.Session{}, &api.LockedError{Until: *locked}
		}
		return api.Session{}, api.ErrUnauthenticated
	}
	if u.Status != api.StatusActive {
		return api.Session{}, api.ErrUnauthenticated
	}
	if err := m.passwordsAllowed(ctx, u); err != nil {
		return api.Session{}, err
	}
	var out api.Session
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if out, err = m.newSession(ctx, u); err != nil {
			return err
		}
		return m.publish(ctx, as(api.EventSignedIn.Draft(user(u.ID), api.SignedIn{User: u.ID, Method: "password"}),
			"user/"+u.ID, "password"))
	})
	return out, err //nolint:wrapcheck // from the transaction's steps
}

// passwordsAllowed refuses a password for anyone but an administrator
// when password sign-in is off. It is checked only once the password is
// right, so it tells nobody else that the account exists.
func (m *Module) passwordsAllowed(ctx context.Context, u store.UserRecord) error {
	set, err := m.settings(ctx)
	if err != nil || set.LocalSignIn || slices.Contains(u.Roles, api.RoleAdministrator) {
		return err
	}
	return api.ErrLocalOff
}

// SignOut ends a session.
func (m *Module) SignOut(ctx context.Context, secret string) error {
	return m.st.DeleteSession(ctx, core.Digest(secret)) //nolint:wrapcheck // the store names it
}

// Accept uses an invitation or reset code to set a password and sign in.
func (m *Module) Accept(ctx context.Context, in api.AcceptInput) (api.Session, error) {
	if err := invalid(core.CheckPassword(in.Password, "")); err != nil {
		return api.Session{}, err
	}
	if in.Name != "" {
		if err := invalid(core.CheckUser(api.UserInput{Name: in.Name, Email: "a@b.co"}, nil)); err != nil {
			return api.Session{}, err
		}
	}
	hash, err := m.hasher.Hash(in.Password)
	if err != nil {
		return api.Session{}, fmt.Errorf("hash: %w", err)
	}
	wrong := invalid([]string{"the link has expired or was already used; ask an administrator for a new one"})
	var out api.Session
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		c, err := m.st.TakeCode(ctx, core.Digest(core.NormaliseCode(in.Code)))
		if errors.Is(err, api.ErrNotFound) ||
			err == nil && (c.Purpose == store.CodeSetup || c.ExpiresAt != nil && !m.clock().Before(*c.ExpiresAt)) {
			return wrong
		}
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		u, err := m.st.UserByID(ctx, c.UserID)
		if err != nil || u.Status == api.StatusDisabled {
			return wrong
		}
		if err := invalid(core.CheckPassword(in.Password, u.Email)); err != nil {
			return err
		}
		// Refused before the code is used up, which the transaction undoes.
		if err := m.passwordsAllowed(ctx, u); err != nil {
			return err
		}
		basedOn := u.Version
		if in.Name != "" {
			u.Name = in.Name
		}
		u.Status, u.PasswordHash = api.StatusActive, hash
		if _, err := m.st.SaveUser(ctx, u, basedOn, m.clock()); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.EndSessions(ctx, u.ID); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.publish(ctx, as(api.EventPasswordSet.Draft(user(u.ID), api.CodeIssued{User: u.ID, Purpose: c.Purpose}),
			"user/"+u.ID, c.Purpose+"-code")); err != nil {
			return err
		}
		out, err = m.newSession(ctx, u)
		return err
	})
	return out, err //nolint:wrapcheck // from the transaction's steps
}

// Me is the context's principal, and a person's roles.
func (m *Module) Me(ctx context.Context) (api.Principal, []string, error) {
	p, ok := api.PrincipalFrom(ctx)
	if !ok || p.Kind == api.KindAnonymous {
		return api.Principal{}, nil, api.ErrUnauthenticated
	}
	if p.Kind != api.KindUser {
		return p, []string{}, nil
	}
	roles, err := m.st.RolesOf(ctx, p.ID)
	return p, roles, err //nolint:wrapcheck // the store names it
}

func (m *Module) person(ctx context.Context, action kernel.Action) (api.Principal, error) {
	p, ok := api.PrincipalFrom(ctx)
	if ok && p.Kind == api.KindApplication {
		return p, fmt.Errorf("%w: only people have personal tokens", api.ErrForbidden)
	}
	return m.must(ctx, action, kernel.IdentitySRN(kernel.ResUser, p.ID))
}

// MyTokens is the signed-in person's tokens.
func (m *Module) MyTokens(ctx context.Context) ([]api.Token, error) {
	p, err := m.person(ctx, kernel.ListPersonalTokens)
	if err != nil {
		return nil, err
	}
	return m.st.Tokens(ctx, api.TokenPersonal, p.ID) //nolint:wrapcheck // the store names it
}

// CreateMyToken issues a personal token.
func (m *Module) CreateMyToken(ctx context.Context, in api.TokenInput) (api.Issued, error) {
	p, err := m.person(ctx, kernel.CreatePersonalToken)
	if err != nil {
		return api.Issued{}, err
	}
	return m.issue(ctx, api.TokenPersonal, p.ID, in)
}

// RevokeMyToken revokes one of the signed-in person's tokens.
func (m *Module) RevokeMyToken(ctx context.Context, id string) error {
	p, err := m.person(ctx, kernel.RevokePersonalToken)
	if err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		name, err := m.tokenName(ctx, id, api.TokenPersonal, p.ID)
		if err != nil {
			return err
		}
		if err := m.st.DeleteToken(ctx, id, api.TokenPersonal, p.ID); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventTokenRevoked.Draft(token(id),
			api.TokenEvent{Token: id, Kind: api.TokenPersonal, Owner: p.ID, Name: name}))
	})
}

func (m *Module) issue(ctx context.Context, kind api.TokenKind, owner string, in api.TokenInput) (api.Issued, error) {
	if err := invalid(core.CheckToken(in)); err != nil {
		return api.Issued{}, err
	}
	prefix := core.PrefixPersonal
	if kind == api.TokenApplication {
		prefix = core.PrefixApplication
	}
	secret, err := core.NewSecret(m.random, prefix)
	if err != nil {
		return api.Issued{}, err //nolint:wrapcheck // names the random source
	}
	id, err := m.id("tok_")
	if err != nil {
		return api.Issued{}, err
	}
	now := m.clock()
	t := store.TokenRecord{Digest: core.Digest(secret), Token: api.Token{
		ID: id, Kind: kind, Name: in.Name, Hint: core.Hint(secret), OwnerID: owner,
		CreatedBy: actor(ctx), CreatedAt: now,
	}}
	if in.ExpiresIn > 0 {
		e := now.Add(in.ExpiresIn)
		t.ExpiresAt = &e
	}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreateToken(ctx, t); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventTokenCreated.Draft(token(id), api.TokenEvent{Token: id, Kind: kind, Owner: owner}))
	})
	return api.Issued{Token: t.Token, Secret: secret}, err //nolint:wrapcheck // from the transaction's steps
}

// Expire deletes expired sessions, tokens and codes.
func (m *Module) Expire(ctx context.Context) error {
	set, err := m.settings(ctx)
	if err != nil {
		return err
	}
	return m.st.Expire(ctx, m.clock(), set) //nolint:wrapcheck // the store names it
}

// Names are what the people, groups, tokens and sign-in providers that
// events refer to are called now, keyed kind/id. Only the audit log asks,
// and it checks its reader may see it first.
func (m *Module) Names(ctx context.Context) (map[string]string, error) {
	return m.st.Names(ctx) //nolint:wrapcheck // the store names it
}
