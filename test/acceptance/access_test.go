package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// demoAccounts reads the sign-in details `identity demo` wrote, by first
// name.
func demoAccounts(t *testing.T, output string) map[string][2]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(output, ".demo-accounts"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][2]string{}
	for _, m := range regexp.MustCompile(`(?m)^(\w+) .*\n  email:\s+(\S+)\n  password:\s+(\S+)`).FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = [2]string{m[2], m[3]}
	}
	if len(out) != 4 {
		t.Fatalf("accounts %v", out)
	}
	return out
}

func signIn(t *testing.T, base string, who [2]string) string {
	t.Helper()
	r := send(t, base, call{method: "POST", path: "/api/v1/session", guard: true,
		body: fmt.Sprintf(`{"email":%q,"password":%q}`, who[0], who[1])})
	if r.status != http.StatusOK || r.cookie() == "" {
		t.Fatalf("sign in %s: %s", who[0], r)
	}
	return r.cookie()
}

// TestAccScopedAssignments: the built binary traces the demo's drawings,
// fills a fresh server with `identity demo`, and serves it; each person
// then sees and changes only what their assignments cover.
func TestAccScopedAssignments(t *testing.T) {
	s := newAutoSite(t)
	for _, f := range []string{"london-l3.svg", "london-g.svg", "manchester-g.svg"} {
		if out, errOut, code := s.run("trace", filepath.Join(repoRoot, "demo", "acme", f)); code != 0 {
			t.Fatalf("trace %s: %d %s %s", f, code, out, errOut)
		}
	}
	if out, errOut, code := s.run("identity", "demo"); code != 0 || !strings.Contains(out, "3 plans on floors") {
		t.Fatalf("demo: %d %s %s", code, out, errOut)
	}
	people := demoAccounts(t, s.output)
	v := serveUnclaimed(t, s)

	plans := map[string]string{}
	for _, e := range s.plans() {
		plans[strings.Join(strings.Split(e.ID, "-")[:2], "-")] = e.ID
	}
	listed := func(cookie string) []string {
		r := send(t, v.base, call{method: "GET", path: "/api/v1/floorplans", cookie: cookie})
		var page struct{ Plans []struct{ ID string } }
		if r.status != http.StatusOK || json.Unmarshal(r.body, &page) != nil {
			t.Fatalf("list: %s", r)
		}
		var out []string
		for _, p := range page.Plans {
			out = append(out, strings.Join(strings.Split(p.ID, "-")[:2], "-"))
		}
		slices.Sort(out)
		return out
	}
	can := func(cookie, plan string) []string {
		r := send(t, v.base, call{method: "GET", path: "/api/v1/floorplans/" + plans[plan] + "/permissions", cookie: cookie})
		var out struct{ Capabilities []string }
		if r.status != http.StatusOK || json.Unmarshal(r.body, &out) != nil {
			t.Fatalf("permissions on %s: %s", plan, r)
		}
		return out.Capabilities
	}

	priya, raj, mia, sam := signIn(t, v.base, people["Priya"]), signIn(t, v.base, people["Raj"]),
		signIn(t, v.base, people["Mia"]), signIn(t, v.base, people["Sam"])
	for name, c := range map[string]struct {
		cookie string
		want   string
	}{
		"Priya": {priya, "london-g london-l3 manchester-g"},
		"Raj":   {raj, "london-g london-l3"},
		"Mia":   {mia, "london-l3"},
		"Sam":   {sam, "london-g manchester-g"},
	} {
		if got := strings.Join(listed(c.cookie), " "); got != c.want {
			t.Errorf("%s lists %q, want %q", name, got, c.want)
		}
	}
	if got := can(mia, "london-l3"); !slices.Equal(got, []string{"plans.view", "plans.edit", "plans.review"}) {
		t.Errorf("Mia on L3: %v", got)
	}
	if got := can(sam, "london-g"); !slices.Equal(got, []string{"plans.view", "plans.review"}) {
		t.Errorf("Sam on London G: %v", got)
	}
	// Opening, and approving, follow the same assignments.
	if r := send(t, v.base, call{method: "GET", path: "/api/v1/floorplans/" + plans["manchester-g"], cookie: mia}); r.status != http.StatusForbidden {
		t.Errorf("Mia opens Manchester: %s", r)
	}
	if r := send(t, v.base, call{method: "POST", path: "/api/v1/floorplans/" + plans["london-l3"] + "/approve", cookie: sam, guard: true, body: `{}`}); r.status != http.StatusForbidden {
		t.Errorf("Sam approves L3: %s", r)
	}
	if r := send(t, v.base, call{method: "POST", path: "/api/v1/floorplans/" + plans["london-g"] + "/approve", cookie: sam, guard: true, body: `{}`}); r.status != http.StatusOK {
		t.Errorf("Sam approves London G: %s", r)
	}
	// Only an organisation administrator manages assignments.
	if r := send(t, v.base, call{method: "GET", path: "/operator/v1/role-assignments", cookie: raj}); r.status != http.StatusForbidden {
		t.Errorf("Raj lists assignments: %s", r)
	}
	r := send(t, v.base, call{method: "GET", path: "/operator/v1/role-assignments", cookie: priya})
	var list struct{ Assignments []struct{ ID, PrincipalName, RoleID string } }
	if r.status != http.StatusOK || json.Unmarshal(r.body, &list) != nil || len(list.Assignments) != 5 {
		t.Fatalf("Priya lists assignments: %s", r)
	}
}
