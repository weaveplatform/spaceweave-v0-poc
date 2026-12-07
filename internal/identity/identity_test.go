package identity_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir/googledirtest"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb/sqldbtest"
)

type kit struct {
	m   *identity.Module
	st  *store.Store
	out *outbox.Store
	dir *googledirtest.Directory
	mu  sync.Mutex
	now time.Time
}

func (k *kit) clock() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now
}

func (k *kit) advance(d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.now = k.now.Add(d)
}

func newKit(t *testing.T, url string) *kit {
	t.Helper()
	db, err := sqldb.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, m := range []sqldb.Migrations{store.Migrations(), outbox.Migrations()} {
		if _, err := db.Migrate(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	k := &kit{st: store.New(db), out: outbox.NewStore(db), now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	if k.dir, err = googledirtest.New(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.dir.Close)
	k.m, err = identity.New(identity.Deps{
		Store: k.st, Hasher: password.New(password.Cheap), OIDC: oidc.New(oidc.Options{}), Now: k.clock,
		Directory: googledir.New(googledir.Options{Endpoint: k.dir.URL}),
		Events:    outbox.NewPublisher(k.out, k.clock, rand.Reader, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// events are what the module has published, newest first.
func (k *kit) events(t *testing.T, typ string) []kernel.Event {
	t.Helper()
	evs, _, err := k.out.Query(t.Context(), outbox.Filter{Type: typ, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// recorded fails unless an event of type typ was published whose data
// holds detail.
func recorded(t *testing.T, k *kit, typ, detail string) kernel.Event {
	t.Helper()
	evs := k.events(t, typ)
	for _, e := range evs {
		if strings.Contains(string(e.Data), detail) {
			return e
		}
	}
	t.Fatalf("no %s with %q in %d events", typ, detail, len(evs))
	return kernel.Event{}
}

const adminPassword = "correct horse battery staple"

// setUp claims the installation and returns the administrator's context.
func (k *kit) setUp(t *testing.T) context.Context {
	t.Helper()
	code, err := k.m.SetupCode(t.Context(), "")
	if err != nil || code == "" {
		t.Fatalf("setup code %q: %v", code, err)
	}
	s, err := k.m.Setup(t.Context(), api.SetupInput{Code: code, Name: "Ada Admin", Email: "Ada@Example.com", Password: adminPassword})
	if err != nil {
		t.Fatal(err)
	}
	// Setting up signs the administrator in, so it counts as a sign-in.
	if u, err := k.st.UserByID(t.Context(), s.Principal.ID); err != nil || u.LastSignInAt == nil {
		t.Fatalf("after setup, last sign-in %v: %v", u.LastSignInAt, err)
	}
	return api.WithPrincipal(t.Context(), s.Principal)
}

// invite adds and activates a person with roles, returning their context
// and session secret.
func (k *kit) invite(t *testing.T, admin context.Context, email string, roles ...string) (context.Context, api.Session) {
	t.Helper()
	_, code, err := k.m.Invite(admin, api.UserInput{Email: email, Name: "Person " + email, Roles: roles})
	if err != nil {
		t.Fatal(err)
	}
	s, err := k.m.Accept(t.Context(), api.AcceptInput{Code: code.Code, Password: "a long enough password"})
	if err != nil {
		t.Fatal(err)
	}
	return api.WithPrincipal(t.Context(), s.Principal), s
}

func TestUnitSQLite(t *testing.T) {
	suite(t, func(t *testing.T) *kit { return newKit(t, "sqlite:"+sqldb.Memory) })
}

func TestAccPostgres(t *testing.T) {
	url := sqldbtest.Postgres(t)
	suite(t, func(t *testing.T) *kit {
		// Each case gets clean tables: the database is shared by the run.
		k := newKit(t, url)
		for _, table := range []string{
			"events", "identity_codes", "identity_tokens", "identity_sessions",
			"identity_role_assignments", "identity_roles", "identity_settings", "identity_sso_attempts",
			"identity_links", "identity_providers", "identity_users", "identity_policies", "identity_policy_versions",
			"identity_policy_attachments", "identity_inline_policies", "identity_boundaries", "identity_guardrails",
			"identity_last_accessed",
		} {
			if _, err := sqldbOpen(t, url).Exec(t.Context(), "DELETE FROM "+table); err != nil {
				t.Fatal(err)
			}
		}
		return k
	})
}

func sqldbOpen(t *testing.T, url string) *sqldb.DB {
	t.Helper()
	db, err := sqldb.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func suite(t *testing.T, open func(*testing.T) *kit) {
	for name, test := range map[string]func(*testing.T, *kit){
		"setup":             testSetup,
		"sessions":          testSessions,
		"sign-in":           testSignIn,
		"invitations":       testInvitations,
		"people":            testPeople,
		"roles":             testRoles,
		"tokens":            testTokens,
		"settings":          testSettings,
		"sso sign-in":       testSSOSignIn,
		"sso accounts":      testSSOAccounts,
		"sso roles":         testSSORoles,
		"sso refusals":      testSSORefusals,
		"sso providers":     testSSOProviders,
		"sso google":        testSSOGoogle,
		"password off":      testPasswordSignInOff,
		"recovery":          testRecovery,
		"events and expiry": testEventsAndExpiry,
		"refusals":          testRefusals,
	} {
		t.Run(name, func(t *testing.T) { test(t, open(t)) })
	}
	for name, test := range iamSuite() {
		t.Run(name, func(t *testing.T) { test(t, open(t)) })
	}
}

func testSetup(t *testing.T, k *kit) {
	ctx := t.Context()
	if needed, err := k.m.SetupNeeded(ctx); !needed || err != nil {
		t.Fatalf("needed %v %v", needed, err)
	}
	if _, err := k.m.SetupCode(ctx, "short"); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("short preset: %v", err)
	}
	code, err := k.m.SetupCode(ctx, "abcde fghij klmno pqrst")
	if err != nil || code != "ABCDE-FGHIJ-KLMNO-PQRST" {
		t.Fatalf("preset %q %v", code, err)
	}
	in := api.SetupInput{Code: "wrong", Name: "Ada", Email: "ada@example.com", Password: adminPassword}
	if _, err := k.m.Setup(ctx, in); !errors.Is(err, api.ErrInvalid) || !strings.Contains(err.Error(), "setup code") {
		t.Fatalf("wrong code: %v", err)
	}
	bad := in
	bad.Code, bad.Email, bad.Password = code, "not an email", "short"
	var inv *api.InvalidError
	if _, err := k.m.Setup(ctx, bad); !errors.As(err, &inv) || len(inv.Problems) != 2 {
		t.Fatalf("bad input: %v", err)
	}
	in.Code = "abcdefghijklmnopqrst" // typed without dashes, in lower case
	s, err := k.m.Setup(ctx, in)
	if err != nil || !strings.HasPrefix(s.Secret, "sws_") || !s.Principal.Has(api.IdentityManage) ||
		s.Principal.Email != "ada@example.com" {
		t.Fatalf("setup %+v %v", s, err)
	}
	if needed, _ := k.m.SetupNeeded(ctx); needed {
		t.Fatal("still needed after setup")
	}
	if _, err := k.m.Setup(ctx, in); !errors.Is(err, api.ErrSetupDone) {
		t.Fatalf("second setup: %v", err)
	}
	if code, err := k.m.SetupCode(ctx, ""); code != "" || err != nil {
		t.Fatalf("setup code after setup %q %v", code, err)
	}
	p, roles, err := k.m.Me(api.WithPrincipal(ctx, s.Principal))
	if err != nil || p.ID != s.Principal.ID || len(roles) != 1 || roles[0] != api.RoleAdministrator {
		t.Fatalf("me %+v %v %v", p, roles, err)
	}
	if _, _, err := k.m.Me(ctx); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("me without a principal: %v", err)
	}
}

func testSessions(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	s, err := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := k.m.Session(ctx, s.Secret); err != nil || p.Via != api.ViaSession || p.Name != "Ada Admin" {
		t.Fatalf("session %+v %v", p, err)
	}
	for _, bad := range []string{"", "swp_nope", "sws_unknown"} {
		if _, err := k.m.Session(ctx, bad); !errors.Is(err, api.ErrUnauthenticated) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// Used within the idle time, a session lasts until its absolute end.
	for range 7 * 24 / 6 {
		k.advance(6 * time.Hour)
		if _, err := k.m.Session(ctx, s.Secret); err != nil {
			break
		}
	}
	if _, err := k.m.Session(ctx, s.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("past seven days: %v", err)
	}
	// Left alone longer than the idle time, it ends.
	s2, _ := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword})
	k.advance(8*time.Hour + time.Second)
	if _, err := k.m.Session(ctx, s2.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("idle: %v", err)
	}
	s3, _ := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword})
	if err := k.m.SignOut(ctx, s3.Secret); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Session(ctx, s3.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("signed out: %v", err)
	}
	// Disabling a person ends their sessions at once.
	_, bob := k.invite(t, admin, "bob@example.com", api.RoleViewer)
	u := k.user(t, admin, "bob@example.com")
	disabled := api.StatusDisabled
	if _, err := k.m.UpdateUser(admin, u.ID, u.Version, api.UserUpdate{Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Session(ctx, bob.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("disabled: %v", err)
	}
}

func (k *kit) user(t *testing.T, admin context.Context, email string) api.User {
	t.Helper()
	page, err := k.m.Users(admin, api.UserQuery{Text: email})
	if err != nil || len(page.Users) != 1 {
		t.Fatalf("find %s: %+v %v", email, page, err)
	}
	return page.Users[0]
}

func testSignIn(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	wrong := api.Credentials{Email: "ADA@example.com ", Password: "not the password"}
	for _, c := range []api.Credentials{
		{Email: "nobody@example.com", Password: adminPassword},
		{Email: "ada@example.com", Password: strings.Repeat("x", 300)},
	} {
		if _, err := k.m.SignIn(ctx, c); !errors.Is(err, api.ErrUnauthenticated) {
			t.Fatalf("%s: %v", c.Email, err)
		}
	}
	for i := 1; i < 10; i++ {
		if _, err := k.m.SignIn(ctx, wrong); !errors.Is(err, api.ErrUnauthenticated) {
			t.Fatalf("failure %d: %v", i, err)
		}
	}
	var locked *api.LockedError
	if _, err := k.m.SignIn(ctx, wrong); !errors.As(err, &locked) || !locked.Until.Equal(k.clock().Add(time.Minute)) {
		t.Fatalf("tenth failure: %v", err)
	}
	right := api.Credentials{Email: "ada@example.com", Password: adminPassword}
	if _, err := k.m.SignIn(ctx, right); !errors.Is(err, api.ErrLocked) || !strings.Contains(err.Error(), "until") {
		t.Fatalf("while locked: %v", err)
	}
	k.advance(time.Minute)
	if _, err := k.m.SignIn(ctx, wrong); !errors.As(err, &locked) || !locked.Until.Equal(k.clock().Add(2*time.Minute)) {
		t.Fatalf("eleventh failure doubles: %v", err)
	}
	k.advance(2 * time.Minute)
	if _, err := k.m.SignIn(ctx, right); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
	if _, err := k.m.SignIn(ctx, wrong); !errors.Is(err, api.ErrUnauthenticated) || errors.Is(err, api.ErrLocked) {
		t.Fatalf("count starts again after a good password: %v", err)
	}
	u := k.user(t, admin, "ada@example.com")
	if u.LastSignInAt == nil || !u.LastSignInAt.Equal(k.clock()) {
		t.Fatalf("last sign-in %v", u.LastSignInAt)
	}
	// An invited person has no password yet.
	if _, _, err := k.m.Invite(admin, api.UserInput{Email: "new@example.com", Name: "New"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.SignIn(ctx, api.Credentials{Email: "new@example.com", Password: "anything at all"}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("invited: %v", err)
	}
}

func testInvitations(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	u, code, err := k.m.Invite(admin, api.UserInput{Email: "Eve@Example.com", Name: "Eve", Roles: []string{api.RoleEditor}})
	if err != nil || u.Status != api.StatusInvited || u.Email != "eve@example.com" || len(u.Roles) != 1 ||
		!code.ExpiresAt.Equal(k.clock().Add(72*time.Hour)) {
		t.Fatalf("invite %+v %+v %v", u, code, err)
	}
	if _, _, err := k.m.Invite(admin, api.UserInput{Email: "eve@example.com", Name: "Eve again"}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("same email: %v", err)
	}
	if _, _, err := k.m.Invite(admin, api.UserInput{Email: "x@example.com", Name: "X", Roles: []string{"wizard"}}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("unknown role: %v", err)
	}
	if _, err := k.m.Accept(ctx, api.AcceptInput{Code: code.Code, Password: "short"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("weak password: %v", err)
	}
	if _, err := k.m.Accept(ctx, api.AcceptInput{Code: code.Code, Password: "Eve@Example.com"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("email as password: %v", err)
	}
	if _, err := k.m.Accept(ctx, api.AcceptInput{Code: code.Code, Name: " bad", Password: "a long enough password"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("bad name: %v", err)
	}
	s, err := k.m.Accept(ctx, api.AcceptInput{Code: strings.ToLower(code.Code), Name: "Eve Evans", Password: "a long enough password"})
	if err != nil || s.Principal.Name != "Eve Evans" || !s.Principal.Has(api.PlansReview) || s.Principal.Has(api.IdentityManage) {
		t.Fatalf("accept %+v %v", s, err)
	}
	if _, err := k.m.Accept(ctx, api.AcceptInput{Code: code.Code, Password: "a long enough password"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("code used twice: %v", err)
	}
	// Non-administrators can't invite; nobody signed in is told to sign in.
	eve := api.WithPrincipal(ctx, s.Principal)
	if _, _, err := k.m.Invite(eve, api.UserInput{Email: "z@example.com", Name: "Z"}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("editor invites: %v", err)
	}
	anon, _ := k.m.Anonymous(ctx)
	if _, _, err := k.m.Invite(api.WithPrincipal(ctx, anon), api.UserInput{}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("anonymous invites: %v", err)
	}
	// A reset ends the person's sessions, lasts an hour, and works once.
	e := k.user(t, admin, "eve@example.com")
	reset, err := k.m.ResetPassword(admin, e.ID)
	if err != nil || !reset.ExpiresAt.Equal(k.clock().Add(time.Hour)) {
		t.Fatalf("reset %+v %v", reset, err)
	}
	if _, err := k.m.Session(ctx, s.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("session after reset: %v", err)
	}
	k.advance(time.Hour)
	if _, err := k.m.Accept(ctx, api.AcceptInput{Code: reset.Code, Password: "another long password"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("expired reset: %v", err)
	}
	// Resetting an invited person sends a fresh invitation; a disabled one
	// must be enabled first.
	inv, _, _ := k.m.Invite(admin, api.UserInput{Email: "late@example.com", Name: "Late"})
	again, err := k.m.ResetPassword(admin, inv.ID)
	if err != nil || !again.ExpiresAt.Equal(k.clock().Add(72*time.Hour)) {
		t.Fatalf("reinvite %+v %v", again, err)
	}
	disabled := api.StatusDisabled
	e = k.user(t, admin, "eve@example.com")
	if _, err := k.m.UpdateUser(admin, e.ID, e.Version, api.UserUpdate{Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.ResetPassword(admin, e.ID); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("reset disabled: %v", err)
	}
	if _, err := k.m.ResetPassword(admin, "usr_nobody"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("reset nobody: %v", err)
	}
}

func testPeople(t *testing.T, k *kit) {
	admin := k.setUp(t)
	k.advance(time.Second) // so newest-first has an order to show
	k.invite(t, admin, "bob@example.com", api.RoleViewer)
	k.advance(time.Second)
	if _, _, err := k.m.Invite(admin, api.UserInput{Email: "carol_x@example.com", Name: "Carol 100%"}); err != nil {
		t.Fatal(err)
	}
	page, err := k.m.Users(admin, api.UserQuery{})
	if err != nil || page.Total != 3 || len(page.Users) != 3 || page.Users[0].Email != "carol_x@example.com" {
		t.Fatalf("all %+v %v", page, err)
	}
	for q, want := range map[api.UserQuery]int{
		{Text: "BOB"}: 1, {Text: "100%"}: 1, {Text: "_"}: 1, {Status: api.StatusInvited}: 1,
		{Count: 1}: 1, {Start: 2, Count: 500}: 1, {Text: "nobody"}: 0,
	} {
		page, err := k.m.Users(admin, q)
		if err != nil || len(page.Users) != want {
			t.Errorf("%+v: %d %v", q, len(page.Users), err)
		}
	}
	if _, err := k.m.Users(admin, api.UserQuery{Status: "gone"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("bad status: %v", err)
	}
	if _, err := k.m.User(admin, "usr_nobody"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("nobody: %v", err)
	}

	ada := k.user(t, admin, "ada@example.com")
	viewer := []string{api.RoleViewer}
	disabled, active, invited := api.StatusDisabled, api.StatusActive, api.StatusInvited
	for name, change := range map[string]api.UserUpdate{
		"demote": {Roles: &viewer}, "disable": {Status: &disabled},
	} {
		if _, err := k.m.UpdateUser(admin, ada.ID, ada.Version, change); !errors.Is(err, api.ErrConflict) ||
			!strings.Contains(err.Error(), "last active administrator") {
			t.Errorf("%s the last administrator: %v", name, err)
		}
	}
	if _, err := k.m.UpdateUser(admin, ada.ID, ada.Version+1, api.UserUpdate{}); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	bob := k.user(t, admin, "bob@example.com")
	both := []string{api.RoleAdministrator, api.RoleViewer}
	name := "Bob Builder"
	bob, err = k.m.UpdateUser(admin, bob.ID, bob.Version, api.UserUpdate{Name: &name, Roles: &both})
	if err != nil || bob.Name != name || len(bob.Roles) != 2 || bob.Version != 3 {
		t.Fatalf("promote %+v %v", bob, err)
	}
	// With a second administrator, the first can step down.
	if _, err := k.m.UpdateUser(admin, ada.ID, ada.Version, api.UserUpdate{Roles: &viewer}); err != nil {
		t.Fatalf("demote with another administrator: %v", err)
	}
	carol := k.user(t, admin, "carol_x@example.com")
	bad := "x\ny"
	unknown := []string{"wizard"}
	for name, change := range map[string]api.UserUpdate{
		"activate invited": {Status: &active}, "to invited": {Status: &invited},
		"bad name": {Name: &bad}, "bad role": {Roles: &unknown},
	} {
		if _, err := k.m.UpdateUser(admin, carol.ID, carol.Version, change); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := k.m.UpdateUser(admin, "usr_nobody", 1, api.UserUpdate{}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("nobody: %v", err)
	}
}

func testRoles(t *testing.T, k *kit) {
	admin := k.setUp(t)
	roles, err := k.m.Roles(admin)
	if err != nil || len(roles) != 3 || roles[0].ID != api.RoleAdministrator || !roles[0].BuiltIn {
		t.Fatalf("roles %+v %v", roles, err)
	}
	in := api.RoleInput{Name: "Plan reviewer", Description: "Reviews"}
	r, err := k.m.CreateRole(admin, in)
	if err != nil || r.ID != "plan-reviewer" || r.Version != 1 {
		t.Fatalf("create %+v %v", r, err)
	}
	if _, err := k.m.CreateRole(admin, in); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("same name: %v", err)
	}
	in.Name = "Plan-Reviewer!" // a different name with the same slug
	r2, err := k.m.CreateRole(admin, in)
	if err != nil || r2.ID != "plan-reviewer-2" {
		t.Fatalf("second %+v %v", r2, err)
	}
	for name, bad := range map[string]api.RoleInput{
		"no name": {},
		"long":    {Name: "L", Description: strings.Repeat("d", 201)},
	} {
		if _, err := k.m.CreateRole(admin, bad); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, s := k.invite(t, admin, "rita@example.com", r.ID)
	if s.Principal.Has(api.PlansView) {
		t.Fatalf("a group with no policies grants %+v", s.Principal.Capabilities)
	}
	if err := k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalGroup, ID: r.ID}, "ViewOnlyAccess"); err != nil {
		t.Fatal(err)
	}
	if p, _ := k.m.Session(t.Context(), s.Secret); !p.Has(api.PlansView) {
		t.Fatal("a group's policy applies to sessions at once")
	}
	in = api.RoleInput{Name: "Plan reviewer", Description: "Reviews plans"}
	r, err = k.m.UpdateRole(admin, r.ID, 1, in)
	if err != nil || r.Version != 2 || r.Description != "Reviews plans" {
		t.Fatalf("update %+v %v", r, err)
	}
	if _, err := k.m.UpdateRole(admin, r.ID, 1, in); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale update: %v", err)
	}
	if _, err := k.m.UpdateRole(admin, r.ID, 2, api.RoleInput{Name: "Plan-Reviewer!"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("rename onto another: %v", err)
	}
	if _, err := k.m.UpdateRole(admin, api.RoleEditor, 1, in); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("built-in: %v", err)
	}
	if _, err := k.m.UpdateRole(admin, "nope", 1, in); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := k.m.DeleteRole(admin, api.RoleViewer, 1); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("delete built-in: %v", err)
	}
	if err := k.m.DeleteRole(admin, r.ID, 1); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := k.m.DeleteRole(admin, r.ID, 2); err != nil {
		t.Fatal(err)
	}
	if p, _ := k.m.Session(t.Context(), s.Secret); p.Has(api.PlansView) {
		t.Fatalf("deleted role still grants %v", p.Capabilities)
	}
	if u := k.user(t, admin, "rita@example.com"); len(u.Roles) != 0 {
		t.Fatalf("assignment survived its role: %v", u.Roles)
	}
}

func testTokens(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	bob, _ := k.invite(t, admin, "bob@example.com", api.RoleEditor)
	issued, err := k.m.CreateMyToken(bob, api.TokenInput{Name: "laptop", ExpiresIn: 24 * time.Hour})
	if err != nil || !strings.HasPrefix(issued.Secret, "swp_") || issued.Token.Hint != issued.Secret[:8] ||
		issued.Token.ExpiresAt == nil {
		t.Fatalf("issue %+v %v", issued, err)
	}
	p, err := k.m.Token(ctx, issued.Secret)
	if err != nil || p.Kind != api.KindUser || p.Name != "Person bob@example.com" || p.TokenID != issued.Token.ID || !p.Has(api.PlansEdit) {
		t.Fatalf("token principal %+v %v", p, err)
	}
	mine, err := k.m.MyTokens(bob)
	if err != nil || len(mine) != 1 || mine[0].LastUsedAt == nil {
		t.Fatalf("mine %+v %v", mine, err)
	}
	for _, bad := range []string{"", "sws_x", "swp_unknown", "swa" + issued.Secret[3:]} {
		if _, err := k.m.Token(ctx, bad); !errors.Is(err, api.ErrUnauthenticated) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	k.advance(24 * time.Hour)
	if _, err := k.m.Token(ctx, issued.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("expired: %v", err)
	}
	forever, _ := k.m.CreateMyToken(bob, api.TokenInput{Name: "ci"})
	if err := k.m.RevokeMyToken(admin, forever.Token.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("someone else's token: %v", err)
	}
	if err := k.m.RevokeMyToken(bob, forever.Token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Token(ctx, forever.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("revoked: %v", err)
	}
	for name, in := range map[string]api.TokenInput{
		"no name": {}, "too long": {Name: "x", ExpiresIn: 400 * 24 * time.Hour},
	} {
		if _, err := k.m.CreateMyToken(bob, in); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A viewer has no personal tokens.
	viewer, _ := k.invite(t, admin, "vic@example.com", api.RoleViewer)
	if _, err := k.m.CreateMyToken(viewer, api.TokenInput{Name: "x"}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("viewer token: %v", err)
	}
	// Disabling the owner stops their tokens.
	again, _ := k.m.CreateMyToken(bob, api.TokenInput{Name: "again"})
	u := k.user(t, admin, "bob@example.com")
	disabled := api.StatusDisabled
	if _, err := k.m.UpdateUser(admin, u.ID, u.Version, api.UserUpdate{Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Token(ctx, again.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("disabled owner: %v", err)
	}

	// Application tokens act as themselves, with only the policies they hold.
	app, err := k.m.CreateApplicationToken(admin, api.TokenInput{Name: "Importer"})
	if err != nil || !strings.HasPrefix(app.Secret, "swa_") {
		t.Fatalf("application %+v %v", app, err)
	}
	if err := k.m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalToken, ID: app.Token.ID}, "FloorPlansFullAccess"); err != nil {
		t.Fatal(err)
	}
	ap, err := k.m.Token(ctx, app.Secret)
	if err != nil || ap.Kind != api.KindApplication || ap.Name != "Importer" || !ap.Has(api.PlansEdit) ||
		ap.Has(api.IdentityManage) || ap.Actor() != "application:"+app.Token.ID {
		t.Fatalf("application principal %+v %v", ap, err)
	}
	if _, err := k.m.MyTokens(api.WithPrincipal(ctx, ap)); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("application's own tokens: %v", err)
	}
	if _, err := k.m.CreateApplicationToken(admin, api.TokenInput{}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("no name: %v", err)
	}
	apps, err := k.m.ApplicationTokens(admin)
	if err != nil || len(apps) != 1 || apps[0].CreatedBy == "" {
		t.Fatalf("applications %+v %v", apps, err)
	}
	if err := k.m.RevokeApplicationToken(admin, app.Token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Token(ctx, app.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("revoked application: %v", err)
	}
	if err := k.m.RevokeApplicationToken(admin, app.Token.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("revoke twice: %v", err)
	}
}

func testSettings(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	s, err := k.m.Settings(admin)
	if err != nil || s.AnonymousViewing || s.SessionIdle != 8*time.Hour || s.Version != 0 {
		t.Fatalf("defaults %+v %v", s, err)
	}
	if p, _ := k.m.Anonymous(ctx); p.Has(api.PlansView) || p.Kind != api.KindAnonymous {
		t.Fatalf("anonymous by default %+v", p)
	}
	s.AnonymousViewing = true
	s, err = k.m.UpdateSettings(admin, 0, s)
	if err != nil || s.Version != 1 {
		t.Fatalf("save %+v %v", s, err)
	}
	if p, _ := k.m.Anonymous(ctx); !p.Has(api.PlansView) || p.Has(api.PlansEdit) {
		t.Fatalf("anonymous viewing %+v", p)
	}
	if err := api.Require(api.WithPrincipal(ctx, api.Principal{Kind: api.KindAnonymous}), api.PlansEdit); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("anonymous edit: %v", err)
	}
	if _, err := k.m.UpdateSettings(admin, 0, s); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale first save: %v", err)
	}
	s.SessionIdle = time.Hour
	if s, err = k.m.UpdateSettings(admin, 1, s); err != nil || s.Version != 2 {
		t.Fatalf("second save %+v %v", s, err)
	}
	if _, err := k.m.UpdateSettings(admin, 1, s); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	for name, bad := range map[string]api.Settings{
		"short":        {SessionIdle: time.Minute, SessionMax: time.Hour},
		"idle > max":   {SessionIdle: 2 * time.Hour, SessionMax: time.Hour},
		"over 90 days": {SessionIdle: time.Hour, SessionMax: 91 * 24 * time.Hour},
	} {
		if _, err := k.m.UpdateSettings(admin, 2, bad); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The new idle time applies to existing sessions.
	sess, _ := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword})
	k.advance(time.Hour)
	if _, err := k.m.Session(ctx, sess.Secret); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("an hour idle: %v", err)
	}
}

func testRecovery(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	k.invite(t, admin, "bob@example.com", api.RoleViewer)
	if _, err := k.m.Recover(ctx, "bob@example.com"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("recover a viewer: %v", err)
	}
	if _, err := k.m.Recover(ctx, "nobody@example.com"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("recover nobody: %v", err)
	}
	// Even a disabled administrator can be recovered; it enables them.
	both := []string{api.RoleAdministrator}
	bob := k.user(t, admin, "bob@example.com")
	if _, err := k.m.UpdateUser(admin, bob.ID, bob.Version, api.UserUpdate{Roles: &both}); err != nil {
		t.Fatal(err)
	}
	ada := k.user(t, admin, "ada@example.com")
	disabled := api.StatusDisabled
	if _, err := k.m.UpdateUser(admin, ada.ID, ada.Version, api.UserUpdate{Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	code, err := k.m.Recover(ctx, "ADA@example.com")
	if err != nil {
		t.Fatal(err)
	}
	s, err := k.m.Accept(ctx, api.AcceptInput{Code: code.Code, Password: "a brand new password"})
	if err != nil || !s.Principal.Has(api.IdentityManage) {
		t.Fatalf("recovered %+v %v", s, err)
	}
}

func testEventsAndExpiry(t *testing.T, k *kit) {
	admin := k.setUp(t)
	ctx := t.Context()
	k.invite(t, admin, "bob@example.com", api.RoleViewer)
	var types []string
	for _, e := range k.events(t, "spaceweave.identity.") {
		types = append(types, strings.TrimPrefix(e.Type, "spaceweave.identity."))
	}
	if want := []string{"user.password_set.v1", "user.invited.v1", "user.created.v1"}; !slices.Equal(types, want) {
		t.Fatalf("events %v, want %v", types, want)
	}
	invited := k.events(t, api.EventUserInvited.Type)[0]
	if !strings.HasPrefix(invited.Actor, "user/usr_") || invited.AuthMethod != "session" ||
		!strings.HasPrefix(string(invited.Subject), "srn:spaceweave:identity::user/usr_") {
		t.Fatalf("invited %+v", invited)
	}
	sess, _ := k.m.SignIn(ctx, api.Credentials{Email: "ada@example.com", Password: adminPassword})
	tok, _ := k.m.CreateMyToken(admin, api.TokenInput{Name: "short", ExpiresIn: time.Hour})
	_, code, _ := k.m.Invite(admin, api.UserInput{Email: "late@example.com", Name: "Late"})
	k.advance(73 * time.Hour)
	if err := k.m.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := k.st.Session(ctx, core.Digest(sess.Secret)); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("idle session kept: %v", err)
	}
	if _, err := k.st.TokenByDigest(ctx, core.Digest(tok.Secret)); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("expired token kept: %v", err)
	}
	if _, err := k.st.TakeCode(ctx, core.Digest(code.Code)); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("expired code kept: %v", err)
	}
}

// TestUnitAdministrationNeedsTheCapability: every administrator call refuses
// a person without identity.manage, and asks anyone not signed in to.
func TestUnitAdministrationNeedsTheCapability(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	admin := k.setUp(t)
	viewer, _ := k.invite(t, admin, "vic@example.com", api.RoleViewer)
	anon, _ := k.m.Anonymous(t.Context())
	calls := map[string]func(context.Context) error{
		"Users":   func(c context.Context) error { _, err := k.m.Users(c, api.UserQuery{}); return err },
		"User":    func(c context.Context) error { _, err := k.m.User(c, "x"); return err },
		"Invite":  func(c context.Context) error { _, _, err := k.m.Invite(c, api.UserInput{}); return err },
		"Update":  func(c context.Context) error { _, err := k.m.UpdateUser(c, "x", 1, api.UserUpdate{}); return err },
		"Reset":   func(c context.Context) error { _, err := k.m.ResetPassword(c, "x"); return err },
		"Roles":   func(c context.Context) error { _, err := k.m.Roles(c); return err },
		"Create":  func(c context.Context) error { _, err := k.m.CreateRole(c, api.RoleInput{}); return err },
		"Edit":    func(c context.Context) error { _, err := k.m.UpdateRole(c, "x", 1, api.RoleInput{}); return err },
		"Delete":  func(c context.Context) error { return k.m.DeleteRole(c, "x", 1) },
		"Get":     func(c context.Context) error { _, err := k.m.Settings(c); return err },
		"Set":     func(c context.Context) error { _, err := k.m.UpdateSettings(c, 0, api.Settings{}); return err },
		"Apps":    func(c context.Context) error { _, err := k.m.ApplicationTokens(c); return err },
		"Issue":   func(c context.Context) error { _, err := k.m.CreateApplicationToken(c, api.TokenInput{}); return err },
		"Revoke":  func(c context.Context) error { return k.m.RevokeApplicationToken(c, "x") },
		"Mine":    func(c context.Context) error { _, err := k.m.MyTokens(c); return err },
		"MyToken": func(c context.Context) error { _, err := k.m.CreateMyToken(c, api.TokenInput{}); return err },
		"Unmine":  func(c context.Context) error { return k.m.RevokeMyToken(c, "x") },
	}
	for name, call := range calls {
		if err := call(api.WithPrincipal(t.Context(), anon)); !errors.Is(err, api.ErrUnauthenticated) {
			t.Errorf("%s anonymously: %v", name, err)
		}
		if strings.HasPrefix(name, "M") || name == "Unmine" {
			continue // a viewer has no tokens.own either, covered in tokens
		}
		if err := call(viewer); !errors.Is(err, api.ErrForbidden) {
			t.Errorf("%s as a viewer: %v", name, err)
		}
	}
}

// TestUnitClosedDatabase: when the database fails, calls report it rather
// than half-succeeding or letting anyone in.
func TestUnitClosedDatabase(t *testing.T) {
	db, err := sqldb.Open(t.Context(), "sqlite:"+sqldb.Memory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(t.Context(), store.Migrations()); err != nil {
		t.Fatal(err)
	}
	m, _ := identity.New(identity.Deps{Store: store.New(db), Hasher: password.New(password.Cheap)})
	admin := api.WithPrincipal(t.Context(), api.Principal{ID: "usr_x", Kind: api.KindUser, Capabilities: api.Capabilities})
	_ = db.Close()
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"Session":   func() error { _, err := m.Session(ctx, "sws_x"); return err },
		"Token":     func() error { _, err := m.Token(ctx, "swp_x"); return err },
		"Anonymous": func() error { _, err := m.Anonymous(ctx); return err },
		"Needed":    func() error { _, err := m.SetupNeeded(ctx); return err },
		"Code":      func() error { _, err := m.SetupCode(ctx, ""); return err },
		"Setup":     func() error { _, err := m.Setup(ctx, api.SetupInput{}); return err },
		"SignIn":    func() error { _, err := m.SignIn(ctx, api.Credentials{Email: "a@b.co", Password: "x"}); return err },
		"SignOut":   func() error { return m.SignOut(ctx, "sws_x") },
		"Accept": func() error {
			_, err := m.Accept(ctx, api.AcceptInput{Code: "x", Password: "long enough pw"})
			return err
		},
		"Me":       func() error { _, _, err := m.Me(admin); return err },
		"Users":    func() error { _, err := m.Users(admin, api.UserQuery{}); return err },
		"Invite":   func() error { _, _, err := m.Invite(admin, api.UserInput{}); return err },
		"Update":   func() error { _, err := m.UpdateUser(admin, "x", 1, api.UserUpdate{}); return err },
		"Reset":    func() error { _, err := m.ResetPassword(admin, "x"); return err },
		"Recover":  func() error { _, err := m.Recover(ctx, "a@b.co"); return err },
		"Roles":    func() error { _, err := m.Roles(admin); return err },
		"Create":   func() error { _, err := m.CreateRole(admin, api.RoleInput{}); return err },
		"Edit":     func() error { _, err := m.UpdateRole(admin, "x", 1, api.RoleInput{}); return err },
		"Delete":   func() error { return m.DeleteRole(admin, "x", 1) },
		"Settings": func() error { _, err := m.Settings(admin); return err },
		"Apps":     func() error { _, err := m.ApplicationTokens(admin); return err },
		"Issue": func() error {
			_, err := m.CreateApplicationToken(admin, api.TokenInput{Name: "x"})
			return err
		},
		"Revoke":  func() error { return m.RevokeApplicationToken(admin, "x") },
		"Mine":    func() error { _, err := m.MyTokens(admin); return err },
		"MyToken": func() error { _, err := m.CreateMyToken(admin, api.TokenInput{Name: "x"}); return err },
		"Unmine":  func() error { return m.RevokeMyToken(admin, "x") },
		"Expire":  func() error { return m.Expire(ctx) },
		"Options": func() error { _, err := m.SignInOptions(ctx); return err },
		"Start":   func() error { _, err := m.StartSSO(ctx, "entra", "http://localhost/cb", "/"); return err },
		"Finish": func() error {
			_, _, err := m.FinishSSO(ctx, api.SSOReturn{Secret: "swo_x", State: "s", Code: "c"})
			return err
		},
		"Providers": func() error { _, err := m.Providers(admin); return err },
		"Provider":  func() error { _, err := m.Provider(admin, "entra"); return err },
		"AddIdP": func() error {
			_, err := m.CreateProvider(admin, api.ProviderInput{Name: "E", Issuer: "https://idp.example.com", ClientID: "c"})
			return err
		},
		"EditIdP": func() error {
			_, err := m.UpdateProvider(admin, "entra", 1, api.ProviderInput{Name: "E", Issuer: "https://idp.example.com", ClientID: "c"})
			return err
		},
		"DropIdP":  func() error { return m.DeleteProvider(admin, "entra", 1) },
		"Policies": func() error { _, err := m.Policies(admin, api.PolicyQuery{}); return err },
		"Policy":   func() error { _, err := m.Policy(admin, "Mine"); return err },
		"NewPolicy": func() error {
			_, err := m.CreatePolicy(admin, api.PolicyInput{Name: "Mine", Document: readPlans})
			return err
		},
		"DropPolicy":  func() error { return m.DeletePolicy(admin, "Mine") },
		"Versions":    func() error { _, err := m.PolicyVersions(admin, "Mine"); return err },
		"Version":     func() error { _, err := m.PolicyVersion(admin, "Mine", "v1"); return err },
		"NewVersion":  func() error { _, err := m.CreatePolicyVersion(admin, "Mine", readPlans, true); return err },
		"DropVersion": func() error { return m.DeletePolicyVersion(admin, "Mine", "v2") },
		"Default":     func() error { _, err := m.SetDefaultPolicyVersion(admin, "Mine", "v1"); return err },
		"Entities":    func() error { _, err := m.PolicyEntities(admin, "ReadOnlyAccess"); return err },
		"Permissions": func() error {
			_, err := m.Permissions(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"})
			return err
		},
		"Attach": func() error {
			return m.AttachPolicy(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, "ReadOnlyAccess")
		},
		"Detach": func() error {
			return m.DetachPolicy(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, "ReadOnlyAccess")
		},
		"Inline": func() error {
			_, err := m.PutInlinePolicy(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, "Mine", readPlans)
			return err
		},
		"DropInline": func() error {
			return m.DeleteInlinePolicy(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, "Mine")
		},
		"Boundary": func() error {
			return m.PutBoundary(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, "ReadOnlyAccess")
		},
		"DropBoundary": func() error { return m.DeleteBoundary(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}) },
		"Guardrails":   func() error { _, err := m.Guardrails(admin); return err },
		"Guard": func() error {
			_, err := m.AttachGuardrail(admin, "FullAccessGuardrail", kernel.OrganisationSRN)
			return err
		},
		"Unguard": func() error { return m.DetachGuardrail(admin, "FullAccessGuardrail", kernel.OrganisationSRN) },
		"Simulate": func() error {
			_, err := m.Simulate(admin, api.SimulationInput{Principal: api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"}, Actions: []string{"*"}})
			return err
		},
		"Advisor": func() error {
			_, err := m.LastAccessed(admin, api.PrincipalRef{Type: api.PrincipalUser, ID: "usr_x"})
			return err
		},
		"Authorize": func() error { _, err := m.Authorize(admin, kernel.GetFloorPlan, plan); return err },
		"Members":   func() error { _, err := m.Members(admin, "editor"); return err },
		"AddMember": func() error { _, err := m.AddMembers(admin, "editor", []string{"usr_x"}); return err },
		"Unmember":  func() error { return m.RemoveMember(admin, "editor", "usr_x") },
		"CheckIdP":  func() error { _, err := m.CheckProvider(admin, "entra"); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s on a closed database", name)
		}
	}
	if _, err := identity.New(identity.Deps{}); err == nil {
		t.Fatal("a module without a store")
	}
}

// testRefusals: a signed-in person refused is recorded, with what they
// tried, on what, and why; someone not signed in is asked to sign in, and
// nothing is recorded.
func testRefusals(t *testing.T, k *kit) {
	admin := k.setUp(t)
	viewer, _ := k.invite(t, admin, "vic@example.com", api.RoleViewer)
	viewer = kernel.WithRequest(viewer, kernel.Request{ID: "req_9", SourceIP: "192.0.2.1"})
	if _, _, err := k.m.Invite(viewer, api.UserInput{Email: "x@example.com", Name: "X"}); !errors.Is(err, api.ErrForbidden) {
		t.Fatalf("viewer invites: %v", err)
	}
	e := recorded(t, k, api.EventAccessDenied.Type, `"action":"identity:CreateUser"`)
	var d api.AccessDenied
	if json.Unmarshal(e.Data, &d) != nil || d.Reason != api.DeniedNoAllow || d.Outcome != kernel.ImplicitDeny ||
		!strings.HasPrefix(e.Actor, "user/") || e.RequestID != "req_9" || e.SourceIP != "192.0.2.1" || e.Subject != d.Resource {
		t.Fatalf("refusal %+v %s", e, e.Data)
	}
	anon, _ := k.m.Anonymous(t.Context())
	before := len(k.events(t, api.EventAccessDenied.Type))
	if _, _, err := k.m.Invite(api.WithPrincipal(t.Context(), anon), api.UserInput{}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("anonymous: %v", err)
	}
	if len(k.events(t, api.EventAccessDenied.Type)) != before {
		t.Fatal("an anonymous request was recorded as refused")
	}
}
