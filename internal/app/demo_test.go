package app

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
	demo, err := SeedDemo(t.Context(), people, places, []string{"london-l3-1", "london-g-1", "manchester-g-1", "extra-1"}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir, generated := site(t)
	plans, err := catalog.Open(c.Output)
	if err != nil {
		t.Fatal(err)
	}
	product := &server.Server{Identity: people, Access: people, Workplace: places, Store: plans}
	operator := &operations.Server{Identity: people, Access: people, Workplace: places}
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

// TestUnitDemoAccess: the demo's people and token each may do what their
// policies allow, through the routes that decide, and nothing more.
func TestUnitDemoAccess(t *testing.T) {
	r, demo := demoRig(t)
	if len(demo.Accounts) != 5 || len(demo.Plans["L3"]) != 2 || len(demo.Plans["G"]) != 1 || len(demo.Plans["M1 G"]) != 1 {
		t.Fatalf("demo %+v", demo.Plans)
	}
	sam, priya, raj, mia := r.signIn(demo.Accounts[0]), r.signIn(demo.Accounts[1]), r.signIn(demo.Accounts[2]), r.signIn(demo.Accounts[3])
	kiosk := demo.Accounts[4].Token

	var all placeTree
	r.expect(exchange{method: "GET", path: "/operator/v1/places", cookie: sam}, 200, &all)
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

	// Lists show only what each may list.
	sites := func(e exchange) string {
		var p placeTree
		r.expect(e, 200, &p)
		var out []string
		for _, s := range p.Sites {
			out = append(out, s.Name)
		}
		return strings.Join(out, " ")
	}
	for who, want := range map[string]string{sam: "London Manchester", priya: "London", raj: "London", mia: "Manchester"} {
		if got := sites(exchange{method: "GET", path: "/api/v1/places", cookie: who}); got != want {
			t.Errorf("places: %q, want %q", got, want)
		}
	}
	if got := sites(exchange{method: "GET", path: "/api/v1/places", token: kiosk}); got != "London Manchester" {
		t.Errorf("kiosk places %q", got)
	}
	if got := sites(exchange{method: "GET", path: "/operator/v1/places", cookie: priya}); got != "London" {
		t.Errorf("Priya's operator places %q", got)
	}

	// Each request is decided on the plan's SRN: allowed reaches the
	// handler (404 here, as the plans weren't traced), denied is 403.
	planCall := func(who, method, plan, verb string, status int) {
		t.Helper()
		e := exchange{method: method, path: "/api/v1/floorplans/" + plan + verb, browser: method != "GET"}
		if strings.HasPrefix(who, "swa_") {
			e.token, e.browser = who, false
		} else {
			e.cookie = who
		}
		r.expect(e, status, nil)
	}
	planCall(sam, "DELETE", "london-g-1", "", 404)           // administrators are exempt from the guardrail
	planCall(priya, "GET", "london-g-1", "", 404)            // London is hers
	planCall(priya, "GET", "manchester-g-1", "", 403)        // Manchester isn't
	planCall(priya, "DELETE", "london-g-1", "", 403)         // the guardrail denies deletion
	planCall(raj, "POST", "london-l3-1", "/approve", 404)    // L3 is his
	planCall(raj, "POST", "london-g-1", "/approve", 403)     // G isn't
	planCall(mia, "POST", "manchester-g-1", "/approve", 404) // until the statement expires
	planCall(mia, "GET", "manchester-g-1", "", 404)
	planCall(mia, "POST", "manchester-g-1", "/retrace", 403) // read-only otherwise
	planCall(kiosk, "GET", "london-g-1", "", 404)
	planCall(kiosk, "POST", "london-g-1", "/approve", 403) // the boundary holds it to reading

	// Places: Priya runs London, not Manchester or the organisation.
	r.expect(exchange{
		method: "POST", path: "/operator/v1/sites/" + ids["London"] + "/buildings", cookie: priya, browser: true,
		body: `{"name":"B2"}`,
	}, 201, nil)
	r.expect(exchange{
		method: "POST", path: "/operator/v1/sites/" + ids["Manchester"] + "/buildings", cookie: priya, browser: true,
		body: `{"name":"M2"}`,
	}, 403, nil)
	r.expect(exchange{method: "POST", path: "/operator/v1/sites", cookie: priya, browser: true, body: `{"name":"Leeds","timezone":"UTC"}`}, 403, nil)

	// Policy administration is Sam's.
	r.expect(exchange{method: "GET", path: "/operator/v1/policies", cookie: raj}, 403, nil)
	var policies struct{ Policies []struct{ Name, Type string } }
	r.expect(exchange{method: "GET", path: "/operator/v1/policies?type=customer-managed", cookie: sam}, 200, &policies)
	if len(policies.Policies) != 2 {
		t.Fatalf("customer policies %+v", policies)
	}
	var users struct {
		Users []struct{ ID, Name, SRN string }
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/users", cookie: sam}, 200, &users)
	userID := map[string]string{}
	for _, u := range users.Users {
		userID[strings.Fields(u.Name)[0]] = u.ID
	}
	var perms struct {
		Attached []struct{ Name, Via string }
		Inline   []struct{ Name string }
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/principals/user/" + userID["Priya"] + "/permissions", cookie: sam}, 200, &perms)
	if len(perms.Attached) != 1 || perms.Attached[0].Name != "LondonFacilitiesAccess" || !strings.HasPrefix(perms.Attached[0].Via, "group:") {
		t.Fatalf("Priya's permissions %+v", perms)
	}

	// The simulator says why.
	var sim struct {
		Results []struct {
			Decision struct {
				Outcome string
				Reasons []struct{ Policy, Sid string }
			}
		}
	}
	simulate := func(user, action, plan, at string) {
		body := fmt.Sprintf(`{"principal":{"type":"user","id":%q},"actions":[%q],"resources":[%q]`, userID[user], action,
			"srn:spaceweave:floorplans::site/"+ids[map[bool]string{true: "Manchester", false: "London"}[strings.HasPrefix(plan, "manchester")]]+"/*")
		if at != "" {
			body += fmt.Sprintf(`,"currentTime":%q`, at)
		}
		r.expect(exchange{method: "POST", path: "/api/v1/policy-simulator", cookie: sam, browser: true, body: body + "}"}, 200, &sim)
	}
	simulate("Priya", "floorplans:DeleteFloorPlan", "london", "")
	if sim.Results[0].Decision.Outcome != "explicitDeny" || sim.Results[0].Decision.Reasons[0].Sid != "OnlyAdministratorsDelete" {
		t.Fatalf("Priya deletes %+v", sim)
	}
	simulate("Mia", "floorplans:ApproveFloorPlan", "manchester", "")
	r.expect(exchange{
		method: "POST", path: "/api/v1/policy-simulator", cookie: mia, browser: true,
		body: `{"principal":{"type":"user","id":"x"},"actions":["*"]}`,
	}, 403, nil)

	// What a page may offer.
	var me struct{ Actions []string }
	r.expect(exchange{method: "GET", path: "/api/v1/me", cookie: mia}, 200, &me)
	if !slices.Contains(me.Actions, "floorplans:ApproveFloorPlan") || slices.Contains(me.Actions, "floorplans:DeleteFloorPlan") {
		t.Fatalf("Mia's actions %v", me.Actions)
	}
	var catalogue struct{ Actions []struct{ Action string } }
	r.expect(exchange{method: "GET", path: "/api/v1/actions", cookie: raj}, 200, &catalogue)
	if len(catalogue.Actions) < 70 {
		t.Fatalf("catalogue %d", len(catalogue.Actions))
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
