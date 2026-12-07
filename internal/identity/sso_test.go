package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc/oidctest"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

const callback = "http://127.0.0.1:8000" + api.CallbackPath

// issuer is a provider for the test, stopped when it ends.
func issuer(t *testing.T) *oidctest.Issuer {
	t.Helper()
	iss, err := oidctest.New("spaceweave", "client-secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iss.Close)
	return iss
}

// provider adds an enabled provider for iss; edit changes it first.
func (k *kit) provider(t *testing.T, admin context.Context, iss *oidctest.Issuer, edit func(*api.ProviderInput)) api.Provider {
	t.Helper()
	secret := iss.ClientSecret
	in := api.ProviderInput{
		Name: "Entra", Issuer: iss.URL, ClientID: iss.ClientID, ClientSecret: &secret, Enabled: true,
		CreateUsers: true, DefaultRoles: []string{api.RoleViewer},
	}
	if edit != nil {
		edit(&in)
	}
	p, err := k.m.CreateProvider(admin, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// back is what the browser brings back from the provider.
func back(t *testing.T, k *kit, iss *oidctest.Issuer, providerID, next string) api.SSOReturn {
	t.Helper()
	start, err := k.m.StartSSO(t.Context(), providerID, callback, next)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(start.Secret, "swo_") || !start.ExpiresAt.Equal(k.clock().Add(10*time.Minute)) {
		t.Fatalf("start %+v", start)
	}
	to, err := iss.SignIn(start.RedirectTo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(to.String(), callback+"?") {
		t.Fatalf("back to %s", to)
	}
	q := to.Query()
	return api.SSOReturn{Secret: start.Secret, State: q.Get("state"), Code: q.Get("code"), Error: q.Get("error")}
}

// sso signs in through providerID as whoever iss was last told.
func (k *kit) sso(t *testing.T, iss *oidctest.Issuer, providerID string) (api.Session, error) {
	t.Helper()
	s, _, err := k.m.FinishSSO(t.Context(), back(t, k, iss, providerID, "/"))
	return s, err
}

func refusedFor(t *testing.T, err error, reason string) {
	t.Helper()
	var sso *api.SSOError
	if !errors.As(err, &sso) || sso.Reason != reason {
		t.Fatalf("%v, want refusal %q", err, reason)
	}
}

func audited(t *testing.T, k *kit, admin context.Context, action, detail string) {
	t.Helper()
	trail, err := k.m.Audit(admin, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(trail, func(e api.AuditEntry) bool {
		return e.Action == action && strings.Contains(e.Detail, detail)
	}) {
		t.Fatalf("no %s %q in %+v", action, detail, trail)
	}
}

func testSSOSignIn(t *testing.T, k *kit) {
	admin := k.setUp(t)
	iss := issuer(t)
	p := k.provider(t, admin, iss, nil)
	opts, err := k.m.SignInOptions(t.Context())
	if err != nil || !opts.LocalSignIn || len(opts.Providers) != 1 || opts.Providers[0] != (api.ProviderButton{ID: p.ID, Name: "Entra"}) {
		t.Fatalf("options %+v %v", opts, err)
	}

	iss.As(map[string]any{"sub": "s1", "email": "Pat@Example.com", "name": "Pat Person"})
	in := back(t, k, iss, p.ID, "/admin.html#roles")
	s, next, err := k.m.FinishSSO(t.Context(), in)
	if err != nil || next != "/admin.html#roles" {
		t.Fatalf("finish %q %v", next, err)
	}
	pr := s.Principal
	if pr.Email != "pat@example.com" || pr.Name != "Pat Person" || !slices.Equal(pr.Capabilities, []api.Capability{api.PlansView}) {
		t.Fatalf("principal %+v", pr)
	}
	if got, err := k.m.Session(t.Context(), s.Secret); err != nil || got.ID != pr.ID {
		t.Fatalf("session %+v %v", got, err)
	}
	u, err := k.m.User(admin, pr.ID)
	if err != nil || u.Source != api.SourceOIDC || u.Status != api.StatusActive || u.LastSignInAt == nil ||
		!slices.Equal(u.Roles, []string{api.RoleViewer}) {
		t.Fatalf("user %+v %v", u, err)
	}
	audited(t, k, admin, "user.create", "pat@example.com from Entra")
	audited(t, k, admin, "sso.sign-in", "through Entra")

	// The same answer again is refused: the attempt was used.
	_, _, err = k.m.FinishSSO(t.Context(), in)
	refusedFor(t, err, api.SSOExpired)
	audited(t, k, admin, "sso.refused", "expired")

	// The subject, not the email, finds the account; a person the
	// provider made takes the provider's name.
	iss.As(map[string]any{"sub": "s1", "email": "pat.new@example.com", "name": "Pat Renamed"})
	again, err := k.sso(t, iss, p.ID)
	if err != nil || again.Principal.ID != pr.ID || again.Principal.Name != "Pat Renamed" {
		t.Fatalf("again %+v %v", again.Principal, err)
	}
	// An unsafe next goes to the floor plans instead.
	if _, next, err := k.m.FinishSSO(t.Context(), back(t, k, iss, p.ID, "https://evil.test/")); err != nil || next != "/" {
		t.Fatalf("next %q %v", next, err)
	}
}

func testSSOAccounts(t *testing.T, k *kit) {
	admin := k.setUp(t)
	iss := issuer(t)
	p := k.provider(t, admin, iss, func(in *api.ProviderInput) { in.CreateUsers = false })

	iss.As(map[string]any{"sub": "s1", "email": "nobody@example.com"})
	_, err := k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSONoAccount)

	// Someone invited but not yet signed in, under the same address.
	bob, _, err := k.m.Invite(admin, api.UserInput{Email: "bob@example.com", Name: "Bob", Roles: []string{api.RoleEditor}})
	if err != nil {
		t.Fatal(err)
	}
	iss.As(map[string]any{"sub": "bob-sub", "email": "bob@example.com", "name": "Robert"})
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSOTaken)

	in := providerInput(p)
	in.LinkByEmail = true
	if p, err = k.m.UpdateProvider(admin, p.ID, p.Version, in); err != nil {
		t.Fatal(err)
	}
	s, err := k.sso(t, iss, p.ID)
	if err != nil || s.Principal.ID != bob.ID || s.Principal.Name != "Bob" || !s.Principal.Has(api.PlansEdit) {
		t.Fatalf("linked %+v %v", s.Principal, err)
	}
	u, _ := k.m.User(admin, bob.ID)
	if u.Status != api.StatusActive || u.Source != api.SourceLocal ||
		!slices.Equal(u.Roles, []string{api.RoleEditor, api.RoleViewer}) {
		t.Fatalf("after linking %+v", u)
	}
	audited(t, k, admin, "sso.link", "bob-sub")

	// Another person at the provider claiming the same address is not Bob.
	iss.As(map[string]any{"sub": "impostor", "email": "bob@example.com"})
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSOTaken)

	disabled := api.StatusDisabled
	if _, err := k.m.UpdateUser(admin, bob.ID, u.Version, api.UserUpdate{Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	iss.As(map[string]any{"sub": "bob-sub", "email": "bob@example.com"})
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSODisabled)

	in = providerInput(p)
	in.Domains = []string{"example.org"}
	if p, err = k.m.UpdateProvider(admin, p.ID, p.Version, in); err != nil {
		t.Fatal(err)
	}
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSODomain)
}

// providerInput is p as an administrator would send it back unchanged.
func providerInput(p api.Provider) api.ProviderInput {
	return api.ProviderInput{
		Vendor: p.Vendor, GoogleGroups: p.GoogleGroups, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, Scopes: p.Scopes, Claims: p.Claims, Domains: p.Domains,
		CreateUsers: p.CreateUsers, LinkByEmail: p.LinkByEmail, DefaultRoles: p.DefaultRoles, GroupRoles: p.GroupRoles,
		Enabled: p.Enabled,
	}
}

func testSSORoles(t *testing.T, k *kit) {
	admin := k.setUp(t)
	iss := issuer(t)
	p := k.provider(t, admin, iss, func(in *api.ProviderInput) {
		in.GroupRoles = []api.GroupRole{{Group: "g-eds", Role: api.RoleEditor}, {Group: "g-admins", Role: api.RoleAdministrator}}
	})
	roles := func(s api.Session) []string {
		t.Helper()
		u, err := k.m.User(admin, s.Principal.ID)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(u.Roles)
		return u.Roles
	}

	iss.As(map[string]any{"sub": "carol", "email": "carol@example.com", "groups": []string{"g-eds", "g-other"}})
	s, err := k.sso(t, iss, p.ID)
	if err != nil || !slices.Equal(roles(s), []string{api.RoleEditor, api.RoleViewer}) || !s.Principal.Has(api.PlansEdit) {
		t.Fatalf("by group %v %v", roles(s), err)
	}
	// The provider's groups are groups relationships can name, and give
	// what an administrator gave the group.
	groups := func() []string {
		t.Helper()
		got, err := k.m.Relationships(admin, api.TupleQuery{Relation: api.RelMember, Subject: "user:" + s.Principal.ID})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range got {
			out = append(out, r.Object+"/"+r.Origin)
		}
		slices.Sort(out)
		return out
	}
	if got := groups(); !slices.Equal(got, []string{"group:g-eds/idp", "group:g-other/idp"}) {
		t.Fatalf("groups from the provider %v", got)
	}
	// Too many groups for the token: roles stay as they were.
	// Microsoft Entra ID's overage: where to ask for the groups instead.
	iss.As(map[string]any{
		"sub": "carol", "email": "carol@example.com", "_claim_names": map[string]any{"groups": "src1"},
		"_claim_sources": map[string]any{"src1": map[string]any{"endpoint": "https://graph.microsoft.com/v1.0/users/x/getMemberObjects"}},
	})
	if s, err = k.sso(t, iss, p.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(roles(s), []string{api.RoleEditor, api.RoleViewer}) {
		t.Fatalf("overage %v", roles(s))
	}
	audited(t, k, admin, "sso.sign-in", "roles unchanged")
	// Leaving the group takes its role away.
	iss.As(map[string]any{"sub": "carol", "email": "carol@example.com", "groups": []string{}})
	if s, err = k.sso(t, iss, p.ID); err != nil || !slices.Equal(roles(s), []string{api.RoleViewer}) || s.Principal.Has(api.PlansEdit) {
		t.Fatalf("left group %v %v", roles(s), err)
	}
	if got := groups(); len(got) != 0 {
		t.Fatalf("groups after leaving them %v", got)
	}
	// A role an administrator gave stays when the group goes.
	u, _ := k.m.User(admin, s.Principal.ID)
	given := []string{api.RoleViewer, api.RoleEditor}
	if _, err := k.m.UpdateUser(admin, u.ID, u.Version, api.UserUpdate{Roles: &given}); err != nil {
		t.Fatal(err)
	}
	if s, err = k.sso(t, iss, p.ID); err != nil || !slices.Equal(roles(s), []string{api.RoleEditor, api.RoleViewer}) {
		t.Fatalf("given by hand %v %v", roles(s), err)
	}

	// The last administrator keeps the role though the group goes.
	iss.As(map[string]any{"sub": "dave", "email": "dave@example.com", "groups": []string{"g-admins"}})
	dave, err := k.sso(t, iss, p.ID)
	if err != nil || !dave.Principal.Has(api.IdentityManage) {
		t.Fatalf("admin by group %+v %v", dave.Principal, err)
	}
	ada, _ := api.PrincipalFrom(admin)
	adaUser, _ := k.m.User(admin, ada.ID)
	off := api.StatusDisabled
	if _, err := k.m.UpdateUser(admin, ada.ID, adaUser.Version, api.UserUpdate{Status: &off}); err != nil {
		t.Fatal(err)
	}
	iss.As(map[string]any{"sub": "dave", "email": "dave@example.com", "groups": []string{}})
	if dave, err = k.sso(t, iss, p.ID); err != nil || !dave.Principal.Has(api.IdentityManage) {
		t.Fatalf("last administrator lost the role: %+v %v", dave.Principal, err)
	}

	// A role a provider gives can't be deleted from under it.
	daveAdmin := api.WithPrincipal(t.Context(), dave.Principal)
	r, err := k.m.CreateRole(daveAdmin, api.RoleInput{Name: "Auditor", Capabilities: []api.Capability{api.PlansView}})
	if err != nil {
		t.Fatal(err)
	}
	in := providerInput(p)
	in.GroupRoles = append(in.GroupRoles, api.GroupRole{Group: "g-audit", Role: r.ID})
	if _, err := k.m.UpdateProvider(daveAdmin, p.ID, p.Version, in); err != nil {
		t.Fatal(err)
	}
	if err := k.m.DeleteRole(daveAdmin, r.ID, r.Version); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "Entra") {
		t.Fatalf("delete a mapped role: %v", err)
	}
}

func testSSORefusals(t *testing.T, k *kit) {
	admin := k.setUp(t)
	iss := issuer(t)
	p := k.provider(t, admin, iss, nil)
	ctx := t.Context()

	_, err := k.m.StartSSO(ctx, "nope", callback, "/")
	refusedFor(t, err, api.SSOUnavailable)
	for _, secret := range []string{"", "sws_not-an-attempt", "swo_unknown"} {
		_, _, err = k.m.FinishSSO(ctx, api.SSOReturn{Secret: secret, State: "s", Code: "c"})
		refusedFor(t, err, api.SSOExpired)
	}

	in := back(t, k, iss, p.ID, "/")
	in.State = "forged"
	_, _, err = k.m.FinishSSO(ctx, in)
	refusedFor(t, err, api.SSOExpired)

	in = back(t, k, iss, p.ID, "/")
	in.Code = ""
	_, _, err = k.m.FinishSSO(ctx, in)
	refusedFor(t, err, api.SSOFailed)

	iss.Refuse("access_denied")
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSODenied)
	iss.Refuse("")

	iss.Tamper(func(c map[string]any) { c["aud"] = "someone-else" })
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSOFailed)
	iss.Tamper(nil)

	iss.As(map[string]any{"sub": "no-mail"})
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSONoEmail)
	iss.As(map[string]any{"sub": "s1", "email": "pat@example.com"})

	// Too slow at the provider.
	in = back(t, k, iss, p.ID, "/")
	k.advance(11 * time.Minute)
	_, _, err = k.m.FinishSSO(ctx, in)
	refusedFor(t, err, api.SSOExpired)

	// Turned off while someone was at the provider.
	in = back(t, k, iss, p.ID, "/")
	off := providerInput(p)
	off.Enabled = false
	if p, err = k.m.UpdateProvider(admin, p.ID, p.Version, off); err != nil {
		t.Fatal(err)
	}
	_, _, err = k.m.FinishSSO(ctx, in)
	refusedFor(t, err, api.SSOUnavailable)
	_, err = k.m.StartSSO(ctx, p.ID, callback, "/")
	refusedFor(t, err, api.SSOUnavailable)
	if opts, _ := k.m.SignInOptions(ctx); len(opts.Providers) != 0 {
		t.Fatalf("a disabled provider is offered: %+v", opts)
	}

	// A provider that can't be reached can't be started.
	gone := issuer(t)
	q := k.provider(t, admin, gone, func(in *api.ProviderInput) { in.Name = "Gone" })
	gone.Close()
	_, err = k.m.StartSSO(ctx, q.ID, callback, "/")
	refusedFor(t, err, api.SSOFailed)

	// Without a way to reach providers, none is offered or started.
	bare, err := identity.New(identity.Deps{Store: k.st, Hasher: password.New(password.Cheap), Now: k.clock})
	if err != nil {
		t.Fatal(err)
	}
	if opts, err := bare.SignInOptions(ctx); err != nil || len(opts.Providers) != 0 {
		t.Fatalf("options without OIDC %+v %v", opts, err)
	}
	if check, err := bare.CheckProvider(admin, q.ID); err != nil || check.OK {
		t.Fatalf("check without OIDC %+v %v", check, err)
	}
}

func testSSOProviders(t *testing.T, k *kit) {
	admin := k.setUp(t)
	viewer, _ := k.invite(t, admin, "viewer@example.com", api.RoleViewer)
	iss := issuer(t)
	if _, err := k.m.Providers(viewer); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("viewer lists providers: %v", err)
	}
	for _, call := range []func() error{
		func() error { _, err := k.m.Provider(viewer, "x"); return err },
		func() error { _, err := k.m.CreateProvider(viewer, api.ProviderInput{}); return err },
		func() error { _, err := k.m.UpdateProvider(viewer, "x", 1, api.ProviderInput{}); return err },
		func() error { return k.m.DeleteProvider(viewer, "x", 1) },
		func() error { _, err := k.m.CheckProvider(viewer, "x"); return err },
	} {
		if err := call(); !errors.Is(err, api.ErrForbidden) {
			t.Fatalf("viewer: %v", err)
		}
	}
	var inv *api.InvalidError
	if _, err := k.m.CreateProvider(admin, api.ProviderInput{Name: "Bad", Issuer: "http://idp.example.com"}); !errors.As(err, &inv) ||
		len(inv.Problems) != 2 {
		t.Fatalf("invalid: %v", err)
	}

	p := k.provider(t, admin, iss, nil)
	if p.ID != "entra" || p.Version != 1 || !p.SecretSet || !slices.Equal(p.Scopes, []string{"openid", "profile", "email"}) {
		t.Fatalf("created %+v", p)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "client-secret") {
		t.Fatalf("the secret is shown: %s", b)
	}
	if _, err := k.m.CreateProvider(admin, providerInput(p)); !errors.As(err, &inv) {
		t.Fatalf("same name: %v", err)
	}
	second := providerInput(p)
	second.Name = "Entra!"
	if q, err := k.m.CreateProvider(admin, second); err != nil || q.ID != "entra-2" {
		t.Fatalf("numbered id %+v %v", q, err)
	}
	list, err := k.m.Providers(admin)
	if err != nil || len(list) != 2 || list[0].ID != "entra" {
		t.Fatalf("list %+v %v", list, err)
	}

	// Left out, the secret is kept; empty, it goes.
	in := providerInput(p)
	in.Name = "Microsoft"
	if p, err = k.m.UpdateProvider(admin, p.ID, 1, in); err != nil || !p.SecretSet || p.Name != "Microsoft" || p.Version != 2 {
		t.Fatalf("kept secret %+v %v", p, err)
	}
	empty := ""
	in.ClientSecret = &empty
	if p, err = k.m.UpdateProvider(admin, p.ID, 2, in); err != nil || p.SecretSet {
		t.Fatalf("removed secret %+v %v", p, err)
	}
	if _, err := k.m.UpdateProvider(admin, p.ID, 2, in); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	unknown := in
	unknown.Name = "Unknown"
	if _, err := k.m.UpdateProvider(admin, "nope", 1, unknown); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	in.Name = "Entra!"
	if _, err := k.m.UpdateProvider(admin, p.ID, 3, in); !errors.As(err, &inv) {
		t.Fatalf("taking another's name: %v", err)
	}
	if got, err := k.m.Provider(admin, p.ID); err != nil || got.Name != "Microsoft" {
		t.Fatalf("get %+v %v", got, err)
	}

	if check, err := k.m.CheckProvider(admin, p.ID); err != nil || !check.OK || check.Issuer != iss.URL || len(check.Problems) != 0 {
		t.Fatalf("check %+v %v", check, err)
	}
	if _, err := k.m.CheckProvider(admin, "nope"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("check unknown: %v", err)
	}

	// Someone signs in, then the provider goes: they keep the account,
	// and a new provider at the same issuer starts afresh.
	secret := iss.ClientSecret
	in.Name, in.ClientSecret = "Microsoft", &secret
	if p, err = k.m.UpdateProvider(admin, p.ID, 3, in); err != nil {
		t.Fatal(err)
	}
	s, err := k.sso(t, iss, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.m.DeleteProvider(admin, p.ID, 1); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := k.m.DeleteProvider(admin, p.ID, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.User(admin, s.Principal.ID); err != nil {
		t.Fatalf("the account went with the provider: %v", err)
	}
	audited(t, k, admin, "provider.delete", "")
	again := k.provider(t, admin, iss, func(in *api.ProviderInput) { in.CreateUsers = false })
	_, err = k.sso(t, iss, again.ID)
	refusedFor(t, err, api.SSOTaken)
	gone := issuer(t)
	bad := k.provider(t, admin, gone, func(in *api.ProviderInput) { in.Name = "Gone" })
	gone.Close()
	if check, err := k.m.CheckProvider(admin, bad.ID); err != nil || check.OK || len(check.Problems) != 1 {
		t.Fatalf("unreachable %+v %v", check, err)
	}
}

func testPasswordSignInOff(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	k.invite(t, admin, "viewer@example.com", api.RoleViewer)
	set, _ := k.m.Settings(admin)
	set.LocalSignIn = false
	if _, err := k.m.UpdateSettings(admin, set.Version, set); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("off with no provider: %v", err)
	}
	iss := issuer(t)
	p := k.provider(t, admin, iss, nil)
	set, err := k.m.UpdateSettings(admin, set.Version, set)
	if err != nil || set.LocalSignIn {
		t.Fatalf("off %+v %v", set, err)
	}
	if opts, _ := k.m.SignInOptions(ctx); opts.LocalSignIn {
		t.Fatal("password sign-in still offered")
	}
	audited(t, k, admin, "settings.update", "password sign-in false")

	if _, err := k.m.SignIn(ctx, api.Credentials{Email: "viewer@example.com", Password: "a long enough password"}); !errors.Is(err, api.ErrLocalOff) {
		t.Fatalf("viewer with the right password: %v", err)
	}
	if _, err := k.m.SignIn(ctx, api.Credentials{Email: "viewer@example.com", Password: "wrong password!!"}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("viewer with a wrong password: %v", err)
	}
	if _, err := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword}); err != nil {
		t.Fatalf("an administrator can always use a password: %v", err)
	}

	// An invitation can't set a password while passwords are off, and
	// isn't used up trying.
	_, code, err := k.m.Invite(admin, api.UserInput{Email: "new@example.com", Name: "New", Roles: []string{api.RoleViewer}})
	if err != nil {
		t.Fatal(err)
	}
	accept := api.AcceptInput{Code: code.Code, Password: "a long enough password"}
	if _, err := k.m.Accept(ctx, accept); !errors.Is(err, api.ErrLocalOff) {
		t.Fatalf("accept: %v", err)
	}

	// The only way in can't be taken away while passwords are off.
	off := providerInput(p)
	off.Enabled = false
	if _, err := k.m.UpdateProvider(admin, p.ID, p.Version, off); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("disable the only provider: %v", err)
	}
	if err := k.m.DeleteProvider(admin, p.ID, p.Version); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("delete the only provider: %v", err)
	}
	k.provider(t, admin, iss, func(in *api.ProviderInput) { in.Name = "Other" })
	if _, err := k.m.UpdateProvider(admin, p.ID, p.Version, off); err != nil {
		t.Fatalf("disable with another on: %v", err)
	}

	set.LocalSignIn = true
	if _, err := k.m.UpdateSettings(admin, set.Version, set); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Accept(ctx, accept); err != nil {
		t.Fatalf("the code was used up by the refusal: %v", err)
	}
}

func testSSOGoogle(t *testing.T, k *kit) {
	admin := k.setUp(t)
	iss := issuer(t)
	key := k.dir.Key
	p := k.provider(t, admin, iss, func(in *api.ProviderInput) {
		in.Vendor, in.Name, in.Domains, in.GoogleGroups, in.DirectoryKey = api.VendorGoogle, "Google", []string{"example.com"}, true, &key
		in.GroupRoles = []api.GroupRole{{Group: "Editors@Example.com", Role: api.RoleEditor}}
	})
	if p.Vendor != api.VendorGoogle || !p.DirectoryKeySet || p.GroupRoles[0].Group != "editors@example.com" {
		t.Fatalf("provider %+v", p)
	}
	if c, err := k.m.CheckProvider(admin, p.ID); err != nil || !c.OK {
		t.Fatalf("check %+v %v", c, err)
	}
	roles := func(s api.Session) []string {
		t.Helper()
		u, err := k.m.User(admin, s.Principal.ID)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(u.Roles)
		return u.Roles
	}

	// A personal Google account with a work address has no hd claim: the
	// address alone doesn't make someone part of the organisation.
	iss.As(map[string]any{"sub": "g-pat", "email": "pat@example.com", "email_verified": true})
	_, err := k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSODomain)
	iss.As(map[string]any{"sub": "g-pat", "email": "pat@gmail.com", "email_verified": true, "hd": "other.com"})
	_, err = k.sso(t, iss, p.ID)
	refusedFor(t, err, api.SSODomain)

	// In the organisation, with roles from the groups Google holds.
	k.dir.Member("pat@example.com", "editors@example.com", "all@example.com")
	iss.As(map[string]any{"sub": "g-pat", "email": "pat@example.com", "email_verified": true, "hd": "Example.com"})
	s, err := k.sso(t, iss, p.ID)
	if err != nil || !slices.Equal(roles(s), []string{api.RoleEditor, api.RoleViewer}) {
		t.Fatalf("by google group %v %v", roles(s), err)
	}
	k.dir.Member("pat@example.com", "all@example.com")
	if s, err = k.sso(t, iss, p.ID); err != nil || !slices.Equal(roles(s), []string{api.RoleViewer}) {
		t.Fatalf("left the group %v %v", roles(s), err)
	}
	// Google refusing: still signed in, roles as they were, and the check
	// says what to do.
	k.dir.Member("pat@example.com", "editors@example.com")
	k.dir.Forbid(true)
	if s, err = k.sso(t, iss, p.ID); err != nil || !slices.Equal(roles(s), []string{api.RoleViewer}) {
		t.Fatalf("directory refused %v %v", roles(s), err)
	}
	audited(t, k, admin, "sso.sign-in", "groups couldn't be read")
	if c, err := k.m.CheckProvider(admin, p.ID); err != nil || c.OK || !strings.Contains(c.Problems[0], "Groups Admin") {
		t.Fatalf("check %+v %v", c, err)
	}
	k.dir.Forbid(false)

	// A module that can't reach Google's directory keeps roles too.
	blind, err := identity.New(identity.Deps{Store: k.st, Hasher: password.New(password.Cheap), OIDC: oidc.New(oidc.Options{}), Now: k.clock})
	if err != nil {
		t.Fatal(err)
	}
	start, err := blind.StartSSO(t.Context(), p.ID, callback, "/")
	if err != nil {
		t.Fatal(err)
	}
	to, err := iss.SignIn(start.RedirectTo)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := blind.FinishSSO(t.Context(), api.SSOReturn{
		Secret: start.Secret, State: to.Query().Get("state"), Code: to.Query().Get("code"),
	}); err != nil {
		t.Fatal(err)
	}
	audited(t, k, admin, "sso.sign-in", "can't reach Google's directory")
	if c, err := blind.CheckProvider(admin, p.ID); err != nil || c.OK {
		t.Fatalf("blind check %+v %v", c, err)
	}

	// What Google needs to be safe, and what only Google takes.
	bad := "{}"
	for name, edit := range map[string]func(*api.ProviderInput){
		"no domains":       func(in *api.ProviderInput) { in.Domains = nil },
		"another issuer":   func(in *api.ProviderInput) { in.Issuer = "https://idp.example.com" },
		"a key not a key":  func(in *api.ProviderInput) { in.DirectoryKey = &bad },
		"groups elsewhere": func(in *api.ProviderInput) { in.Vendor, in.Issuer = api.VendorOkta, "https://x.okta.com" },
		"an unknown kind":  func(in *api.ProviderInput) { in.Vendor = "ping" },
	} {
		in := providerInput(p)
		edit(&in)
		var inv *api.InvalidError
		if _, err := k.m.UpdateProvider(admin, p.ID, p.Version, in); !errors.As(err, &inv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	long := strings.Repeat("x", 10001)
	in := providerInput(p)
	in.DirectoryKey = &long
	if _, err := k.m.UpdateProvider(admin, p.ID, p.Version, in); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("long key: %v", err)
	}
	in = providerInput(p)
	in.Vendor, in.GoogleGroups, in.DirectoryKey = api.VendorOIDC, false, &key
	if _, err := k.m.UpdateProvider(admin, p.ID, p.Version, in); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("a key for another vendor: %v", err)
	}
	// Leaving Google drops the key; an issuer left blank is Google's.
	in.DirectoryKey = nil
	other, err := k.m.UpdateProvider(admin, p.ID, p.Version, in)
	if err != nil || other.DirectoryKeySet || other.Vendor != api.VendorOIDC {
		t.Fatalf("left google %+v %v", other, err)
	}
	g, err := k.m.CreateProvider(admin, api.ProviderInput{Vendor: api.VendorGoogle, Name: "G2", ClientID: "c", Domains: []string{"example.com"}})
	if err != nil || g.Issuer != api.GoogleIssuer || g.GoogleGroups {
		t.Fatalf("google defaults %+v %v", g, err)
	}
}
