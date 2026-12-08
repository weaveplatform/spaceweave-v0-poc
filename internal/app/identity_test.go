package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	server "github.com/weaveplatform/spaceweave/internal/floorplans/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/gateway/operations"
	"github.com/weaveplatform/spaceweave/internal/identity"
	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	idstore "github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

const testPassword = "correct horse battery"

// rig is the real identity module behind the real router, with the
// product and operator servers mounted as serve mounts them.
type rig struct {
	t      *testing.T
	router http.Handler
	people *identity.Module
	conf   config.Config
	events *Events
}

func newRig(t *testing.T) *rig {
	t.Helper()
	c := config.Default()
	c.Output = t.TempDir()
	dbs, err := OpenDatabases(t.Context(), c, Schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbs.Close() })
	ev, err := OpenEvents(dbs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	people, err := identity.New(identity.Deps{
		Store: idstore.New(dbs.For("identity")), Hasher: password.New(password.Cheap), OIDC: oidc.New(oidc.Options{}),
		Events: ev.Publisher,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev.Module.Name(people.Names)
	dir, generated := site(t)
	product := &server.Server{Identity: people, SetupCodeFile: SetupCodeFile(c)}
	operator := &operations.Server{Identity: people, Events: ev.Module}
	return &rig{t: t, people: people, conf: c, events: ev, router: Router(dir, generated, nil, product.Handler(), Surfaces{
		Product: product.ProductHandler(), Operator: operator.Handler(), Identity: people,
		SSO: idhttp.SSO(people, slog.New(slog.DiscardHandler)),
	})}
}

type exchange struct {
	method, path, body string
	token, cookie      string
	// browser marks a cookie request from the site's own page.
	browser bool
	origin  string
}

func (r *rig) do(e exchange) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(e.method, e.path, strings.NewReader(e.body))
	req.Host = "localhost"
	if e.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	if e.cookie != "" {
		req.Header.Set("Cookie", e.cookie)
	}
	// Every product write carries the header, as the SDK and the page
	// send it; only a cookie write that isn't from the page lacks it.
	if e.browser || e.method != http.MethodGet && e.cookie == "" {
		req.Header.Set("X-Spaceweave", "1")
	}
	if e.origin != "" {
		req.Header.Set("Origin", e.origin)
	}
	w := httptest.NewRecorder()
	r.router.ServeHTTP(w, req)
	return w
}

func (r *rig) expect(e exchange, status int, into any) *httptest.ResponseRecorder {
	r.t.Helper()
	w := r.do(e)
	if w.Code != status {
		r.t.Fatalf("%s %s: %d %s", e.method, e.path, w.Code, w.Body)
	}
	if into != nil {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			r.t.Fatalf("%s %s: %v %s", e.method, e.path, err, w.Body)
		}
	}
	return w
}

func cookieOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "spaceweave_session" && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie flags: %+v", c)
			}
			return c.Name + "=" + c.Value
		}
	}
	t.Fatalf("no session cookie: %v", w.Header())
	return ""
}

// claim sets up with the code the server would have written.
func (r *rig) claim() (cookie, token string) {
	r.t.Helper()
	file, err := PrepareSetup(r.t.Context(), r.people, r.conf, "", slog.New(slog.DiscardHandler))
	if err != nil {
		r.t.Fatal(err)
	}
	code, _ := os.ReadFile(file)
	var state struct {
		Needed   bool
		CodeFile string
	}
	r.expect(exchange{method: "GET", path: "/api/v1/setup"}, 200, &state)
	if !state.Needed || state.CodeFile != file {
		r.t.Fatalf("setup state %+v", state)
	}
	r.expect(exchange{
		method: "POST", path: "/api/v1/setup",
		body: `{"code":"WRONG","name":"Ada","email":"ada@example.test","password":"` + testPassword + `"}`,
	}, 422, nil)
	w := r.expect(exchange{
		method: "POST", path: "/api/v1/setup",
		body: fmt.Sprintf(`{"code":%q,"name":"Ada","email":"ada@example.test","password":%q}`, strings.TrimSpace(string(code)), testPassword),
	}, 201, nil)
	cookie = cookieOf(r.t, w)
	var issued struct{ Secret string }
	r.expect(exchange{method: "POST", path: "/api/v1/me/tokens", cookie: cookie, browser: true, body: `{"name":"tools","expiresInDays":30}`}, 201, &issued)
	return cookie, issued.Secret
}

func TestUnitIdentityThroughTheRouter(t *testing.T) {
	r := newRig(t)
	cookie, admin := r.claim()

	// Signed in, by cookie and by token.
	var me struct {
		Name         string
		Kind         string
		Roles        []string
		Capabilities []string
	}
	r.expect(exchange{method: "GET", path: "/api/v1/me", cookie: cookie}, 200, &me)
	if me.Name != "Ada" || me.Kind != "user" || me.Roles[0] != "administrator" || len(me.Capabilities) != 8 {
		t.Fatalf("me %+v", me)
	}
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: admin}, 200, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/setup"}, 200, nil)
	r.expect(exchange{
		method: "POST", path: "/api/v1/setup",
		body: `{"code":"X","name":"Eve","email":"eve@example.test","password":"` + testPassword + `"}`,
	}, 404, nil)

	// A cookie's writes need the header, and an Origin of this host.
	r.expect(exchange{method: "POST", path: "/api/v1/me/tokens", cookie: cookie, body: `{"name":"x"}`}, 403, nil)
	r.expect(exchange{
		method: "POST", path: "/api/v1/me/tokens", cookie: cookie, browser: true, origin: "https://evil.example",
		body: `{"name":"x"}`,
	}, 403, nil)

	// Tokens.
	var tokens struct{ Tokens []struct{ ID, Name string } }
	r.expect(exchange{method: "GET", path: "/api/v1/me/tokens", token: admin}, 200, &tokens)
	if len(tokens.Tokens) != 1 || tokens.Tokens[0].Name != "tools" {
		t.Fatalf("tokens %+v", tokens)
	}
	var extra struct {
		Secret string
		Token  struct{ ID string }
	}
	r.expect(exchange{method: "POST", path: "/api/v1/me/tokens", token: admin, body: `{"name":"spare"}`}, 201, &extra)
	r.expect(exchange{method: "DELETE", path: "/api/v1/me/tokens/" + extra.Token.ID, token: admin}, 204, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: extra.Secret}, 401, nil)
	r.expect(exchange{method: "DELETE", path: "/api/v1/me/tokens/" + extra.Token.ID, token: admin}, 404, nil)
	r.expect(exchange{method: "POST", path: "/api/v1/me/tokens", token: admin, body: `{"name":""}`}, 400, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: "swp_nonsense"}, 401, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: "not a bearer"}, 401, nil)

	// People.
	var invited struct {
		User       struct{ ID string }
		Invitation struct{ Code string }
	}
	r.expect(exchange{
		method: "POST", path: "/operator/v1/users", token: admin,
		body: `{"email":"Bob@Example.test","name":"Bob","roles":["editor"]}`,
	}, 201, &invited)
	r.expect(exchange{
		method: "POST", path: "/operator/v1/users", token: admin,
		body: `{"email":"bob@example.test","name":"Bob"}`,
	}, 409, nil)
	r.expect(exchange{method: "POST", path: "/operator/v1/users", token: admin, body: `{"email":"nope","name":"N"}`}, 422, nil)
	w := r.expect(exchange{
		method: "POST", path: "/api/v1/invitations/accept",
		body: fmt.Sprintf(`{"code":%q,"password":%q,"name":"Robert"}`, invited.Invitation.Code, testPassword),
	}, 200, &me)
	bob := cookieOf(t, w)
	if me.Name != "Robert" || me.Roles[0] != "editor" {
		t.Fatalf("accepted %+v", me)
	}
	r.expect(exchange{
		method: "POST", path: "/api/v1/invitations/accept",
		body: fmt.Sprintf(`{"code":%q,"password":%q}`, invited.Invitation.Code, testPassword),
	}, 422, nil)
	r.expect(exchange{method: "GET", path: "/operator/v1/users", cookie: bob}, 403, nil)
	var page struct {
		Users []struct {
			ID      string
			Version int
		}
		Total int
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/users?q=bob&status=active&start=0&count=10", token: admin}, 200, &page)
	if page.Total != 1 || page.Users[0].ID != invited.User.ID {
		t.Fatalf("users %+v", page)
	}
	var user struct{ Version int }
	r.expect(exchange{method: "GET", path: "/operator/v1/users/" + invited.User.ID, token: admin}, 200, &user)
	r.expect(exchange{method: "GET", path: "/operator/v1/users/nobody", token: admin}, 404, nil)
	r.expect(exchange{
		method: "PATCH", path: fmt.Sprintf("/operator/v1/users/%s?basedOn=%d", invited.User.ID, user.Version+5),
		token: admin, body: `{"name":"Rob"}`,
	}, 409, nil)
	r.expect(exchange{
		method: "PATCH", path: fmt.Sprintf("/operator/v1/users/%s?basedOn=%d", invited.User.ID, user.Version),
		token: admin, body: `{"status":"disabled"}`,
	}, 200, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me", cookie: bob}, 401, nil)
	var reset struct{ Code string }
	r.expect(exchange{method: "POST", path: "/operator/v1/users/" + invited.User.ID + "/password-reset", token: admin}, 409, nil)
	r.expect(exchange{method: "POST", path: "/operator/v1/users/nobody/password-reset", token: admin}, 404, &reset)

	// Sign in, out, and lockout.
	w = r.expect(exchange{
		method: "POST", path: "/api/v1/session",
		body: `{"email":"ada@example.test","password":"` + testPassword + `"}`,
	}, 200, nil)
	again := cookieOf(t, w)
	w = r.expect(exchange{method: "DELETE", path: "/api/v1/session", cookie: again, browser: true}, 204, nil)
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("sign-out cookie %q", w.Header().Get("Set-Cookie"))
	}
	w = r.do(exchange{method: "GET", path: "/api/v1/me", cookie: again})
	if w.Code != 401 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("ended session: %d %v", w.Code, w.Header())
	}
	for range 9 {
		r.expect(exchange{method: "POST", path: "/api/v1/session", body: `{"email":"ada@example.test","password":"wrong wrong wrong"}`}, 401, nil)
	}
	// The tenth wrong password suspends sign-in, even with the right one.
	r.expect(exchange{method: "POST", path: "/api/v1/session", body: `{"email":"ada@example.test","password":"wrong wrong wrong"}`}, 429, nil)
	var problem struct{ Type string }
	w = r.expect(exchange{
		method: "POST", path: "/api/v1/session",
		body: `{"email":"ada@example.test","password":"` + testPassword + `"}`,
	}, 429, &problem)
	if w.Header().Get("Retry-After") == "" || problem.Type != "urn:spaceweave:problem:too-many-requests" {
		t.Fatalf("lockout: %v %+v", w.Header(), problem)
	}

	// Groups and their members.
	var roles struct {
		Groups []struct {
			ID          string
			MemberCount int
			Policies    []string
		}
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/groups", token: admin}, 200, &roles)
	if len(roles.Groups) != 3 || roles.Groups[0].MemberCount != 1 || roles.Groups[0].Policies[0] != "AdministratorAccess" {
		t.Fatalf("roles %+v", roles)
	}
	var role struct {
		ID      string
		Version int
	}
	r.expect(exchange{
		method: "POST", path: "/operator/v1/groups", token: admin,
		body: `{"name":"Floor wardens","description":"Walk the floors"}`,
	}, 201, &role)
	r.expect(exchange{method: "POST", path: "/operator/v1/groups", token: admin, body: `{"name":"Bad","capabilities":["plans.view"]}`}, 400, nil)
	var members struct {
		Members []struct{ ID, Email string }
	}
	groupMembers := "/operator/v1/groups/" + role.ID + "/members"
	r.expect(exchange{
		method: "POST", path: groupMembers, token: admin,
		body: fmt.Sprintf(`{"userIds":[%q]}`, invited.User.ID),
	}, 200, &members)
	if len(members.Members) != 1 || members.Members[0].ID != invited.User.ID {
		t.Fatalf("members %+v", members)
	}
	r.expect(exchange{method: "POST", path: groupMembers, token: admin, body: `{"userIds":[]}`}, 422, nil)
	r.expect(exchange{method: "GET", path: groupMembers, token: admin}, 200, &members)
	r.expect(exchange{method: "DELETE", path: groupMembers + "/" + invited.User.ID, token: admin}, 204, nil)
	r.expect(exchange{method: "DELETE", path: groupMembers + "/" + invited.User.ID, token: admin}, 404, nil)
	var self struct{ ID string }
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: admin}, 200, &self)
	var refused struct{ Detail string }
	r.expect(exchange{method: "DELETE", path: "/operator/v1/groups/administrator/members/" + self.ID, token: admin}, 409, &refused)
	if !strings.Contains(refused.Detail, "last active administrator") {
		t.Fatalf("last administrator: %+v", refused)
	}
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/groups/%s?basedOn=%d", role.ID, role.Version), token: admin,
		body: `{"name":"Wardens"}`,
	}, 200, &role)
	r.expect(exchange{
		method: "PUT", path: "/operator/v1/groups/administrator?basedOn=1", token: admin,
		body: `{"name":"Admins"}`,
	}, 409, nil)
	r.expect(exchange{method: "DELETE", path: fmt.Sprintf("/operator/v1/groups/%s?basedOn=%d", role.ID, role.Version), token: admin}, 204, nil)
	r.expect(exchange{method: "DELETE", path: fmt.Sprintf("/operator/v1/groups/%s?basedOn=%d", role.ID, role.Version), token: admin}, 404, nil)
	r.expect(exchange{method: "GET", path: groupMembers, token: admin}, 404, nil)

	// Settings and anonymous viewing.
	var set struct{ SessionIdleMinutes, SessionMaxHours, Version int }
	r.expect(exchange{method: "GET", path: "/operator/v1/access-settings", token: admin}, 200, &set)
	if set.SessionIdleMinutes != 480 || set.SessionMaxHours != 168 {
		t.Fatalf("settings %+v", set)
	}
	r.expect(exchange{method: "GET", path: "/", token: ""}, 401, nil)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", set.Version), token: admin,
		body: `{"anonymousViewing":true,"sessionIdleMinutes":1,"sessionMaxHours":24}`,
	}, 422, nil)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", set.Version), token: admin,
		body: `{"anonymousViewing":true,"sessionIdleMinutes":60,"sessionMaxHours":24}`,
	}, 200, nil)
	r.expect(exchange{method: "GET", path: "/"}, 200, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me"}, 401, nil)

	// Application tokens.
	var app struct {
		Secret string
		Token  struct{ ID string }
	}
	r.expect(exchange{
		method: "POST", path: "/operator/v1/application-tokens", token: admin,
		body: `{"name":"kiosk","expiresInDays":7}`,
	}, 201, &app)
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: app.Secret}, 200, &me)
	if me.Kind != "application" {
		t.Fatalf("application me %+v", me)
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/users", token: app.Secret}, 403, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me/tokens", token: app.Secret}, 403, nil)
	r.expect(exchange{method: "GET", path: "/operator/v1/application-tokens", token: admin}, 200, &tokens)
	if len(tokens.Tokens) != 1 {
		t.Fatalf("application tokens %+v", tokens)
	}
	r.expect(exchange{method: "DELETE", path: "/operator/v1/application-tokens/" + app.Token.ID, token: admin}, 204, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: app.Secret}, 401, nil)

	var audit struct {
		Events []struct{ Type, Summary string }
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/events?limit=200", token: admin}, 200, &audit)
	if len(audit.Events) < 5 || audit.Events[0].Summary == "" {
		t.Fatalf("audit log %+v", audit)
	}
}

// broken is an identity whose database has gone.
func TestUnitIdentityUnavailable(t *testing.T) {
	r := newRig(t)
	_, admin := r.claim()
	db, err := sqldb.Open(t.Context(), r.conf.DatabaseURLFor("identity"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "DROP TABLE identity_tokens"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	r.expect(exchange{method: "GET", path: "/api/v1/me", token: admin}, 503, nil)
}

func TestUnitIdentityNotServed(t *testing.T) {
	dir, generated := site(t)
	product := &server.Server{}
	operator := &operations.Server{}
	auth := people{tokens: map[string]idapi.Principal{"admin": who(idapi.Capabilities...)}}
	router := Router(dir, generated, nil, product.Handler(), Surfaces{
		Product: product.ProductHandler(), Operator: operator.Handler(), Identity: auth,
	})
	for _, path := range []string{"/api/v1/setup", "/api/v1/me", "/operator/v1/users", "/operator/v1/access-settings"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "localhost"
		req.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestUnitPrepareSetup(t *testing.T) {
	r := newRig(t)
	log := slog.New(slog.DiscardHandler)
	file, err := PrepareSetup(t.Context(), r.people, r.conf, "", log)
	if err != nil || file != SetupCodeFile(r.conf) {
		t.Fatal(file, err)
	}
	// Windows has no Unix permission bits: Stat reports 0666 for any writable file.
	if st, err := os.Stat(file); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatal(st, err)
	}
	// A preset code is never written, and an old file goes.
	if file, err := PrepareSetup(t.Context(), r.people, r.conf, "abcd-efgh-ijkl-mnop", log); err != nil || file != "" {
		t.Fatal(file, err)
	}
	if _, err := os.Stat(SetupCodeFile(r.conf)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preset left the file")
	}
	if _, err := PrepareSetup(t.Context(), r.people, r.conf, "short", log); err == nil {
		t.Fatal("short preset")
	}
	// The file can't be written.
	blocked := r.conf
	blocked.Output = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked.Output, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareSetup(t.Context(), r.people, blocked, "", log); err == nil {
		t.Fatal("unwritable output")
	}
	// Once set up, housekeeping removes the file.
	if _, err := PrepareSetup(t.Context(), r.people, r.conf, "", log); err != nil {
		t.Fatal(err)
	}
	r.claim()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { Housekeep(ctx, r.people, r.conf, time.Millisecond, log); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(SetupCodeFile(r.conf)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("setup code not removed")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if file, err := PrepareSetup(t.Context(), r.people, r.conf, "", log); err != nil || file != "" {
		t.Fatal("set up already", file, err)
	}
}

func TestUnitOpenIdentity(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	dbs, err := OpenDatabases(t.Context(), c, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenIdentity(dbs, slog.Default(), nil); err == nil {
		t.Fatal("identity without its database")
	}
	dbs, err = OpenDatabases(t.Context(), c, Schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dbs.Close() }()
	if _, err := OpenIdentity(dbs, slog.Default(), nil); err != nil {
		t.Fatal(err)
	}
}
