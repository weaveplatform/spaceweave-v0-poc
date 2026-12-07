package app

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	server "github.com/weaveplatform/spaceweave/internal/floorplans/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/floorplans/adapters/localimport/catalog"
	"github.com/weaveplatform/spaceweave/internal/gateway/operations"
	"github.com/weaveplatform/spaceweave/internal/identity"
	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	idstore "github.com/weaveplatform/spaceweave/internal/identity/store"
)

// demoRig is the router over real identity and real places, filled by
// SeedDemo, as `make demo` leaves a server.
func demoRig(t *testing.T) (*rig, Demo) {
	t.Helper()
	c := config.Default()
	c.Output = t.TempDir()
	dbs, err := OpenDatabases(t.Context(), c, Schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbs.Close() })
	people, err := identity.New(identity.Deps{
		Store: idstore.New(dbs.For("identity")), Hasher: password.New(password.Cheap), OIDC: oidc.New(oidc.Options{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	places, err := OpenWorkplace(c)
	if err != nil {
		t.Fatal(err)
	}
	demo, err := SeedDemo(t.Context(), people, places, []string{"london-l3-1", "london-g-1", "extra-1", "extra-2"}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir, generated := site(t)
	plans, err := catalog.Open(c.Output)
	if err != nil {
		t.Fatal(err)
	}
	product := &server.Server{Identity: people, Workplace: places, Store: plans}
	operator := &operations.Server{Identity: people, Workplace: places}
	r := &rig{t: t, people: people, conf: c, router: Router(dir, generated, nil, product.Handler(), Surfaces{
		Product: product.ProductHandler(), Operator: operator.Handler(), Identity: people,
		SSO: idhttp.SSO(people, slog.New(slog.DiscardHandler)),
	})}
	return r, demo
}

func (r *rig) signIn(a DemoAccount) string {
	r.t.Helper()
	w := r.expect(exchange{
		method: "POST", path: "/api/v1/session", browser: true,
		body: fmt.Sprintf(`{"email":%q,"password":%q}`, a.Email, a.Password),
	}, 200, nil)
	return cookieOf(r.t, w)
}

type placeTree struct {
	Sites []struct {
		ID, Name  string
		Buildings []struct {
			ID, Name string
			Floors   []struct{ ID, Name string }
		}
	}
}

// TestUnitDemoAccess: the demo's four people each see and may change what
// their assignments cover, through every route that checks.
func TestUnitDemoAccess(t *testing.T) {
	r, demo := demoRig(t)
	if len(demo.Accounts) != 4 || len(demo.Plans["L3"]) != 2 || len(demo.Plans["G"]) != 2 || len(demo.Plans["M1 G"]) != 0 {
		t.Fatalf("demo %+v", demo.Plans)
	}
	priya, raj, mia, sam := r.signIn(demo.Accounts[0]), r.signIn(demo.Accounts[1]), r.signIn(demo.Accounts[2]), r.signIn(demo.Accounts[3])

	var all placeTree
	r.expect(exchange{method: "GET", path: "/operator/v1/places", cookie: priya}, 200, &all)
	ids := map[string]string{}
	for _, s := range all.Sites {
		ids[s.Name] = s.ID
		for _, b := range s.Buildings {
			ids[b.Name] = b.ID
			for _, f := range b.Floors {
				ids[s.Name+" "+f.Name] = f.ID
			}
		}
	}
	if len(all.Sites) != 2 || ids["London L3"] == "" {
		t.Fatalf("places %+v", all)
	}

	// Lists show only what each holds.
	sites := func(cookie, path string) []string {
		var p placeTree
		r.expect(exchange{method: "GET", path: path, cookie: cookie}, 200, &p)
		var out []string
		for _, s := range p.Sites {
			out = append(out, s.Name)
		}
		return out
	}
	for who, want := range map[string]string{priya: "London Manchester", raj: "London", mia: "London", sam: "London Manchester"} {
		if got := strings.Join(sites(who, "/api/v1/places"), " "); got != want {
			t.Errorf("places: %q, want %q", got, want)
		}
	}
	if got := sites(raj, "/operator/v1/places"); len(got) != 1 || got[0] != "London" {
		t.Errorf("Raj's operator places %v", got)
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/places", cookie: mia}, 403, nil)

	// Places: Raj runs London, not Manchester or the organisation.
	r.expect(exchange{
		method: "PUT", path: "/operator/v1/sites/" + ids["Manchester"], cookie: raj, browser: true,
		body: `{"name":"Mancunia","timezone":"UTC"}`,
	}, 403, nil)
	r.expect(exchange{
		method: "POST", path: "/operator/v1/sites", cookie: raj, browser: true,
		body: `{"name":"Leeds","timezone":"UTC"}`,
	}, 403, nil)
	r.expect(exchange{
		method: "POST", path: "/operator/v1/buildings/" + ids["B1"] + "/floors", cookie: raj, browser: true,
		body: `{"name":"L4","ordinal":4}`,
	}, 201, nil)

	// Permissions say where.
	var perms struct {
		Permissions []struct {
			Capability string
			Everywhere bool
			Places     []struct{ Kind, ID string }
		}
	}
	r.expect(exchange{method: "GET", path: "/api/v1/me/permissions", cookie: mia}, 200, &perms)
	if len(perms.Permissions) != 3 || perms.Permissions[1].Capability != "plans.edit" || perms.Permissions[1].Everywhere ||
		perms.Permissions[1].Places[0].ID != ids["London L3"] {
		t.Fatalf("Mia's permissions %+v", perms)
	}

	// Assignments are an organisation administrator's.
	var list struct {
		Assignments []struct {
			ID, PrincipalID, PrincipalName, RoleID, Origin string
			Scope                                          struct{ Kind, ID string }
			ValidUntil                                     *time.Time
		}
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/role-assignments", cookie: raj}, 403, nil)
	r.expect(exchange{method: "GET", path: "/operator/v1/role-assignments", cookie: priya}, 200, &list)
	if len(list.Assignments) != 5 {
		t.Fatalf("assignments %+v", list)
	}
	var miaID, samReview string
	for _, a := range list.Assignments {
		if strings.HasPrefix(a.PrincipalName, "Mia") {
			miaID = a.PrincipalID
		}
		if a.ValidUntil != nil {
			samReview = a.ID
		}
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/role-assignments?principalId=" + miaID, cookie: priya}, 200, &list)
	if len(list.Assignments) != 1 || list.Assignments[0].Scope.Kind != "floor" {
		t.Fatalf("Mia's %+v", list)
	}

	var decision struct {
		Allowed bool
		Reasons []string
	}
	check := func(capability, kind, id string) {
		r.expect(exchange{
			method: "POST", path: "/operator/v1/access-check", cookie: priya, browser: true,
			body: fmt.Sprintf(`{"userId":%q,"capability":%q,"place":{"kind":%q,"id":%q}}`, miaID, capability, kind, id),
		}, 200, &decision)
	}
	check("plans.edit", "floor", ids["London L3"])
	if !decision.Allowed || len(decision.Reasons) != 1 || decision.Reasons[0] != list.Assignments[0].ID {
		t.Fatalf("Mia edits L3: %+v", decision)
	}
	check("plans.edit", "floor", ids["London G"])
	if decision.Allowed || len(decision.Reasons) != 0 {
		t.Fatalf("Mia edits G: %+v", decision)
	}

	var made struct{ ID string }
	r.expect(exchange{
		method: "POST", path: "/operator/v1/role-assignments", cookie: priya, browser: true,
		body: fmt.Sprintf(`{"principalType":"group","principalId":"leads","roleId":"viewer","scope":{"kind":"site","id":%q}}`, ids["Manchester"]),
	}, 201, &made)
	r.expect(exchange{
		method: "POST", path: "/operator/v1/role-assignments", cookie: priya, browser: true,
		body: `{"principalType":"user","principalId":"usr_nobody","roleId":"viewer","scope":{"kind":"organisation","id":"default"}}`,
	}, 422, nil)
	var groups struct{ Groups []string }
	r.expect(exchange{method: "GET", path: "/operator/v1/groups", cookie: priya}, 200, &groups)
	if len(groups.Groups) != 1 || groups.Groups[0] != "leads" {
		t.Fatalf("groups %+v", groups)
	}
	r.expect(exchange{method: "DELETE", path: "/operator/v1/role-assignments/" + made.ID, cookie: priya, browser: true}, 204, nil)
	r.expect(exchange{method: "DELETE", path: "/operator/v1/role-assignments/" + made.ID, cookie: priya, browser: true}, 404, nil)

	// Sam's review of London G ends when its assignment goes.
	r.expect(exchange{method: "GET", path: "/api/v1/me/permissions", cookie: sam}, 200, &perms)
	if len(perms.Permissions) != 2 {
		t.Fatalf("Sam's permissions %+v", perms)
	}
	r.expect(exchange{method: "DELETE", path: "/operator/v1/role-assignments/" + samReview, cookie: priya, browser: true}, 204, nil)
	r.expect(exchange{method: "GET", path: "/api/v1/me/permissions", cookie: sam}, 200, &perms)
	if len(perms.Permissions) != 1 || perms.Permissions[0].Capability != "plans.view" {
		t.Fatalf("Sam's permissions after %+v", perms)
	}
}

func TestUnitDemoNeedsAFreshServer(t *testing.T) {
	r, _ := demoRig(t)
	places, err := OpenWorkplace(r.conf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SeedDemo(t.Context(), r.people, places, nil, time.Hour, time.Now()); !errors.Is(err, ErrNotFresh) {
		t.Fatalf("second demo: %v", err)
	}
}
