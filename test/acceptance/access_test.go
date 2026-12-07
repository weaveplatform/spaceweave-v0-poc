package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// demoAccounts reads the sign-in details `identity demo` wrote, by first
// name; the application token's secret is under its name.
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
	for _, m := range regexp.MustCompile(`(?m)^(\S+)\n  token:\s+(\S+)`).FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = [2]string{m[2]}
	}
	if len(out) != 5 {
		t.Fatalf("accounts %v", out)
	}
	return out
}

func signIn(t *testing.T, base string, who [2]string) string {
	t.Helper()
	r := send(t, base, call{
		method: "POST", path: "/api/v1/session", guard: true,
		body: fmt.Sprintf(`{"email":%q,"password":%q}`, who[0], who[1]),
	})
	if r.status != http.StatusOK || r.cookie() == "" {
		t.Fatalf("sign in %s: %s", who[0], r)
	}
	return r.cookie()
}

// TestAccPolicies: the built binary traces the demo's drawings, fills a
// fresh server with `identity demo`, and serves it; each person and the
// kiosk token then sees and changes only what their policies allow, and
// the simulator says why.
func TestAccPolicies(t *testing.T) {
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
	listed := func(c call) string {
		c.method, c.path = "GET", "/api/v1/floorplans"
		r := send(t, v.base, c)
		var page struct{ Plans []struct{ ID, SRN string } }
		if r.status != http.StatusOK || json.Unmarshal(r.body, &page) != nil {
			t.Fatalf("list: %s", r)
		}
		var out []string
		for _, p := range page.Plans {
			out = append(out, strings.Join(strings.Split(p.ID, "-")[:2], "-"))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	may := func(cookie, plan string) (string, []string) {
		r := send(t, v.base, call{method: "GET", path: "/api/v1/floorplans/" + plans[plan] + "/permissions", cookie: cookie})
		var out struct {
			SRN     string
			Actions []string
		}
		if r.status != http.StatusOK || json.Unmarshal(r.body, &out) != nil {
			t.Fatalf("permissions on %s: %s", plan, r)
		}
		return out.SRN, out.Actions
	}

	sam, priya, raj, mia := signIn(t, v.base, people["Sam"]), signIn(t, v.base, people["Priya"]),
		signIn(t, v.base, people["Raj"]), signIn(t, v.base, people["Mia"])
	kiosk := people["lobby-kiosk"][0]

	// The demo leaves an audit log to look at.
	if seeded := auditLog(t, v.base, sam, url.Values{"type": {"spaceweave.identity.user.invited"}}); len(seeded) < 3 {
		t.Fatal("the demo left no audit log")
	}
	// Two subscribers: one to group changes, one to floor plans whose
	// endpoint is down at first.
	groups := newHookReceiver(t, http.StatusNoContent)
	subscribe(t, v.base, sam, groups, http.StatusNoContent, "spaceweave.identity.group.*")
	down := newHookReceiver(t, http.StatusServiceUnavailable)
	plansSub := subscribe(t, v.base, sam, down, http.StatusServiceUnavailable, "spaceweave.floorplans.*")
	for name, c := range map[string]struct {
		call call
		want string
	}{
		"Sam":   {call{cookie: sam}, "london-g london-l3 manchester-g"},
		"Priya": {call{cookie: priya}, "london-g london-l3"},
		"Raj":   {call{cookie: raj}, "london-l3"},
		"Mia":   {call{cookie: mia}, "manchester-g"},
		"kiosk": {call{token: kiosk}, "london-g london-l3 manchester-g"},
	} {
		if got := listed(c.call); got != c.want {
			t.Errorf("%s lists %q, want %q", name, got, c.want)
		}
	}
	srn, got := may(raj, "london-l3")
	if !strings.HasPrefix(srn, "srn:spaceweave:floorplans::site/") || !strings.Contains(srn, "/floor/") ||
		!slices.Contains(got, "floorplans:UpdateFloorPlan") || slices.Contains(got, "floorplans:DeleteFloorPlan") {
		t.Errorf("Raj on L3: %s %v", srn, got)
	}
	if _, got := may(priya, "london-g"); slices.Contains(got, "floorplans:DeleteFloorPlan") || !slices.Contains(got, "floorplans:RetraceFloorPlan") {
		t.Errorf("Priya on London G: %v", got)
	}
	if _, got := may(sam, "london-g"); !slices.Contains(got, "floorplans:DeleteFloorPlan") {
		t.Errorf("Sam on London G: %v", got)
	}
	// Requests follow the same decisions.
	for _, c := range []struct {
		who      call
		method   string
		plan     string
		verb     string
		status   int
		describe string
	}{
		{call{cookie: raj}, "GET", "london-g", "", http.StatusForbidden, "Raj opens London G"},
		{call{cookie: mia}, "GET", "london-l3", "", http.StatusForbidden, "Mia opens London L3"},
		{call{cookie: mia}, "POST", "manchester-g", "/approve", http.StatusOK, "Mia approves Manchester G"},
		{call{cookie: priya}, "DELETE", "london-g", "", http.StatusForbidden, "Priya deletes London G"},
		{call{token: kiosk}, "POST", "london-g", "/approve", http.StatusForbidden, "the kiosk approves London G"},
		{call{cookie: raj}, "POST", "london-l3", "/approve", http.StatusOK, "Raj approves L3"},
		{call{cookie: priya}, "POST", "manchester-g", "/retrace", http.StatusForbidden, "Priya retraces Manchester G"},
	} {
		c.who.method, c.who.path = c.method, "/api/v1/floorplans/"+plans[c.plan]+c.verb
		if c.method != "GET" {
			c.who.guard, c.who.body = true, `{}`
		}
		if r := send(t, v.base, c.who); r.status != c.status {
			t.Errorf("%s: %s", c.describe, r)
		}
	}
	// Policy administration is the administrators'.
	if r := send(t, v.base, call{method: "GET", path: "/operator/v1/policies", cookie: raj}); r.status != http.StatusForbidden {
		t.Errorf("Raj lists policies: %s", r)
	}
	r := send(t, v.base, call{method: "GET", path: "/operator/v1/guardrails", cookie: sam})
	var gs struct{ Guardrails []struct{ PolicyID string } }
	if r.status != http.StatusOK || json.Unmarshal(r.body, &gs) != nil || len(gs.Guardrails) != 1 {
		t.Fatalf("Sam lists guardrails: %s", r)
	}
	var me struct{ ID string }
	if r := send(t, v.base, call{method: "GET", path: "/api/v1/me", cookie: priya}); r.status != http.StatusOK || json.Unmarshal(r.body, &me) != nil {
		t.Fatalf("me: %s", r)
	}
	r = send(t, v.base, call{
		method: "POST", path: "/api/v1/policy-simulator", cookie: sam, guard: true,
		body: fmt.Sprintf(`{"principal":{"type":"user","id":%q},"actions":["floorplans:DeleteFloorPlan"],"resources":[%q]}`, me.ID, srn),
	})
	var sim struct {
		Results []struct {
			Decision struct {
				Outcome string
				Reasons []struct{ Policy, Sid string }
			}
		}
	}
	if r.status != http.StatusOK || json.Unmarshal(r.body, &sim) != nil || sim.Results[0].Decision.Outcome != "explicitDeny" ||
		sim.Results[0].Decision.Reasons[0].Policy != "DenyPlanDeletion" {
		t.Fatalf("simulate Priya deleting: %s", r)
	}

	// Membership: taking Priya out of London facilities takes London away
	// from her at once; putting her back returns it. Both are audited.
	members := "/operator/v1/groups/london-facilities/members"
	var list struct{ Members []struct{ ID string } }
	if r := send(t, v.base, call{method: "GET", path: members, cookie: sam}); r.status != http.StatusOK ||
		json.Unmarshal(r.body, &list) != nil || len(list.Members) != 1 || list.Members[0].ID != me.ID {
		t.Fatalf("London facilities members: %s", r)
	}
	if r := send(t, v.base, call{method: "DELETE", path: members + "/" + me.ID, cookie: sam, guard: true}); r.status != http.StatusNoContent {
		t.Fatalf("remove Priya: %s", r)
	}
	if r := send(t, v.base, call{method: "GET", path: "/api/v1/floorplans", cookie: priya}); r.status != http.StatusForbidden {
		t.Fatalf("Priya out of the group lists plans: %s", r)
	}
	if r := send(t, v.base, call{
		method: "POST", path: members, cookie: sam, guard: true,
		body: fmt.Sprintf(`{"userIds":[%q]}`, me.ID),
	}); r.status != http.StatusOK {
		t.Fatalf("add Priya: %s", r)
	}
	if got := listed(call{cookie: priya}); got != "london-g london-l3" {
		t.Fatalf("Priya back in the group sees %q", got)
	}
	removed := groups.await(t, "spaceweave.identity.group.member_removed.v1")
	if removed.id != removed.event.ID || removed.event.Sequence == 0 || !strings.Contains(string(removed.event.Data), me.ID) ||
		!strings.HasPrefix(removed.event.Actor, "user/") {
		t.Fatalf("member removed: %+v", removed)
	}
	if added := groups.await(t, "spaceweave.identity.group.member_added.v1"); added.event.ID == removed.event.ID {
		t.Fatal("one event for both")
	}

	// Approvals are in the audit log, in words.
	approved := auditLog(t, v.base, sam, url.Values{"type": {"spaceweave.floorplans.floor_plan.approved"}})
	if len(approved) < 2 || !strings.Contains(approved[0].Summary, "approved") || approved[0].ActorName == "" ||
		!strings.HasPrefix(approved[0].Event.Subject, "srn:spaceweave:floorplans::site/") {
		t.Fatalf("approved: %+v", approved)
	}
	// So is Priya being refused, with what she tried and why.
	denied := auditLog(t, v.base, sam, url.Values{"type": {"spaceweave.identity.access.denied"}, "actor": {"user/" + me.ID}})
	i := slices.IndexFunc(denied, func(it auditItem) bool {
		return strings.Contains(string(it.Event.Data), `"action":"floorplans:RetraceFloorPlan"`)
	})
	if i < 0 || denied[i].Outcome != "refused" || !strings.Contains(string(denied[i].Event.Data), `"reason":"no-allow"`) ||
		!strings.Contains(denied[i].Summary, "was refused") {
		t.Fatalf("denied: %+v", denied)
	}

	// The floor plan subscriber was down: its delivery waits to be
	// retried; once it is back, redelivering sends it now.
	const approvedType = "spaceweave.floorplans.floor_plan.approved.v1"
	dlv := awaitDelivery(t, v.base, sam, plansSub, approvedType, "retrying")
	down.set(down.secret, http.StatusOK)
	if r := send(t, v.base, call{
		method: "POST", path: "/operator/v1/event-subscriptions/" + plansSub + "/deliveries/" + dlv + "/redeliver",
		cookie: sam, guard: true,
	}); r.status != http.StatusAccepted {
		t.Fatalf("redeliver: %s", r)
	}
	down.await(t, approvedType)
	awaitDelivery(t, v.base, sam, plansSub, approvedType, "succeeded")
}
