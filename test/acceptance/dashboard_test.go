package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb/sqldbtest"
	operator "github.com/weaveplatform/spaceweave/pkg/client/operator"
)

const (
	dashboardAPI      = "/operator/v1/dashboard"
	dashboardViewPath = dashboardAPI + "/view"
	dashboardViewBody = `{"columns":1,"cards":[{"cardId":"workplaceCoverage","column":1,"visible":true},{"cardId":"needsAttention","column":1,"visible":false}]}`
)

func dashboardDatabases(t *testing.T, test func(*testing.T, *site)) {
	t.Helper()
	for _, db := range []struct {
		name string
		url  func(*testing.T) string
	}{
		{"SQLite", sqldbtest.SQLite},
		{"PostgreSQL", sqldbtest.Postgres},
	} {
		t.Run(db.name, func(t *testing.T) {
			s := newAutoSite(t)
			// Register database cleanup before starting any server.
			s.env = append(s.env, "SPACEWEAVE_DATABASE_URL="+db.url(t), "SPACEWEAVE_RATE_EXPENSIVE=0/1m")
			test(t, s)
		})
	}
}

func dashboardJSON[T any](t *testing.T, server *serving, req call, expected int) T {
	t.Helper()
	response := send(t, server.base, req)
	var body T
	if response.status != expected || json.Unmarshal(response.body, &body) != nil {
		t.Fatalf("%s %s: %s, want %d and JSON", req.method, req.path, response, expected)
	}
	if strings.HasPrefix(req.path, dashboardAPI) && response.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%s %s: personalised cache policy missing", req.method, req.path)
	}
	return body
}

func dashboardPlace(t *testing.T, server *serving, path, payload string) string {
	t.Helper()
	place := dashboardJSON[struct{ ID string }](t, server, call{
		method: http.MethodPost, path: "/operator/v1/" + path, body: payload, token: server.token,
	}, http.StatusCreated)
	if place.ID == "" {
		t.Fatalf("%s created without an ID", path)
	}
	return place.ID
}

func dashboardSeedPlaces(t *testing.T, server *serving) (north, south, floor string) {
	t.Helper()
	north = dashboardPlace(t, server, "sites", `{"name":"North","timezone":"UTC"}`)
	south = dashboardPlace(t, server, "sites", `{"name":"South","timezone":"UTC"}`)
	for _, entry := range []struct{ site, name string }{{north, "First"}, {north, "Second"}, {south, "Third"}} {
		building := dashboardPlace(t, server, "sites/"+entry.site+"/buildings", fmt.Sprintf(`{"name":%q}`, entry.name))
		id := dashboardPlace(t, server, "buildings/"+building+"/floors", `{"name":"Level One","ordinal":1}`)
		if floor == "" {
			floor = id
		}
	}
	return north, south, floor
}

func dashboardSessionID(t *testing.T, server *serving, cookie string) string {
	t.Helper()
	out := dashboardJSON[struct{ ID string }](t, server, call{
		method: http.MethodGet, path: "/api/v1/me", cookie: cookie,
	}, 200)
	return out.ID
}

func dashboardPolicy(t *testing.T, server *serving, person, name string, statements ...kernel.Statement) string {
	t.Helper()
	doc, err := json.Marshal(kernel.Document{Version: kernel.PolicyVersion, Statement: statements})
	if err != nil {
		t.Fatal(err)
	}
	dashboardJSON[operator.ManagedPolicy](t, server, call{
		method: http.MethodPost, path: "/operator/v1/policies", token: server.token, body: fmt.Sprintf(`{"name":%q,"document":%q}`, name, doc),
	}, 201)
	path := "/operator/v1/principals/user/" + person + "/attached-policies/" + name
	if r := send(t, server.base, call{method: http.MethodPut, path: path, token: server.token}); r.status != 204 {
		t.Fatalf("attach dashboard fixture policy: %s", r)
	}
	return path
}

func dashboardCount(t *testing.T, snapshot operator.AdminDashboardSnapshot, card operator.DashboardCardId, bucket operator.DashboardBucketId) int {
	t.Helper()
	for _, c := range snapshot.Cards {
		if c.Id != card {
			continue
		}
		for _, b := range c.Buckets {
			if b.Id == bucket {
				return b.Count
			}
		}
	}
	t.Fatalf("missing %s/%s in %+v", card, bucket, snapshot.Cards)
	return 0
}

func TestAccAdminDashboardScopedReads(t *testing.T) {
	dashboardDatabases(t, testDashboardScopedReads)
}

func testDashboardScopedReads(t *testing.T, s *site) {
	if out, errOut, code := s.run("trace", filepath.Join(repoRoot, "demo", "acme", "london-g.svg")); code != 0 {
		t.Fatalf("trace review fixture: %d %s %s", code, out, errOut)
	}
	server := serve(t, s)
	north, south, floor := dashboardSeedPlaces(t, server)
	viewer := invite(t, server.base, server.token, "viewer@example.test", "viewer")
	lead := invite(t, server.base, server.token, "lead@example.test", "viewer")
	application := applicationToken(t, server.base, server.token)
	const items = dashboardAPI + "/cards/workplaceCoverage/items?bucket=floors&limit=1"
	for _, req := range []call{
		{method: http.MethodGet, path: dashboardAPI},
		{method: http.MethodGet, path: items},
		{method: http.MethodGet, path: dashboardViewPath},
		{method: http.MethodPut, path: dashboardViewPath + "?basedOn=0", body: dashboardViewBody},
		{method: http.MethodDelete, path: dashboardViewPath + "?basedOn=0"},
	} {
		dashboardJSON[operator.Problem](t, server, req, 401)
		req.token = application
		dashboardJSON[operator.Problem](t, server, req, 403)
	}
	none := dashboardJSON[operator.AdminDashboardSnapshot](t, server, call{method: http.MethodGet, path: dashboardAPI, cookie: viewer}, 200)
	if len(none.Cards) != 0 || none.Cards == nil || len(none.SiteChoices) != 0 {
		t.Fatalf("view-only dashboard must be empty: %+v", none)
	}
	places := "srn:spaceweave:places::site/" + north
	plans := "srn:spaceweave:floorplans::site/" + north + "/*"
	policyPath := dashboardPolicy(t, server, dashboardSessionID(t, server, lead), "NorthDashboardResponsibilities",
		kernel.Statement{Effect: kernel.Allow, Action: kernel.StringList{"places:ListSites"}, Resource: kernel.StringList{places}},
		kernel.Statement{Effect: kernel.Allow, Action: kernel.StringList{"places:GetFloor", "places:UpdateFloor"}, Resource: kernel.StringList{places + "/*"}},
		kernel.Statement{Effect: kernel.Allow, Action: kernel.StringList{"floorplans:GetFloorPlan", "floorplans:ApproveFloorPlan"}, Resource: kernel.StringList{plans}},
		kernel.Statement{Effect: kernel.Allow, Action: kernel.StringList{"events:ListEvents"}, Resource: kernel.StringList{string(kernel.EventLogSRN)}},
	)
	p := s.plans()[0].ID
	assign := "/operator/v1/floors/" + floor + "/plans/" + p + "?basedOn=1"
	dashboardJSON[operator.Floor](t, server, call{method: http.MethodPut, path: assign, token: server.token}, 200)
	request := call{method: http.MethodGet, path: dashboardAPI + "?siteId=" + north, cookie: lead}
	snapshot := dashboardJSON[operator.AdminDashboardSnapshot](t, server, request, 200)
	if len(snapshot.SiteChoices) != 1 || snapshot.SiteChoices[0].Id != north ||
		snapshot.Scope.SiteId == nil || *snapshot.Scope.SiteId != north {
		t.Fatalf("wrong site scope: %+v", snapshot)
	}
	if got := dashboardCount(t, snapshot, "workplaceCoverage", "floors"); got != 2 {
		t.Fatalf("expected only two North floors, got %d", got)
	}
	if got := dashboardCount(t, snapshot, "needsAttention", "reviewPlans"); got != 1 {
		t.Fatalf("expected one authorised draft, got %d", got)
	}
	for _, c := range snapshot.Cards {
		if c.Id == "peopleAccess" {
			t.Fatal("people data was visible to a place manager")
		}
		if c.Id == "auditActivity" && c.Scope != "organisationWide" {
			t.Fatalf("audit data was site-filtered: %+v", c)
		}
	}
	auditCount := dashboardCount(t, snapshot, "auditActivity", "recent")
	log := dashboardJSON[operator.AdminDashboardItemsPage](t, server, call{
		method: http.MethodGet, path: dashboardAPI + "/cards/auditActivity/items?bucket=recent&limit=2&siteId=" + north, cookie: lead,
	}, 200)
	if auditCount < 2 || len(log.Items) != 2 || log.Items[0].AuditEvent == nil || log.Items[1].AuditEvent == nil ||
		log.Items[0].AuditEvent.At.Before(log.Items[1].AuditEvent.At) {
		t.Fatalf("wrong audit projection: %+v", log)
	}
	request.path = dashboardAPI + "?siteId=" + south
	dashboardJSON[operator.Problem](t, server, request, 404)
	request.path = dashboardAPI + "/cards/workplaceCoverage/items?bucket=invalid"
	dashboardJSON[operator.Problem](t, server, request, 422)
	request.path = items + "&siteId=" + north
	first := dashboardJSON[operator.AdminDashboardItemsPage](t, server, request, 200)
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("expected the first equal-name floor and a cursor: %+v", first)
	}
	request.path += "&cursor=" + url.QueryEscape(*first.NextCursor)
	second := dashboardJSON[operator.AdminDashboardItemsPage](t, server, request, 200)
	if len(second.Items) != 1 || second.NextCursor != nil || first.Items[0].Id >= second.Items[0].Id ||
		len(first.Items)+len(second.Items) != dashboardCount(t, snapshot, "workplaceCoverage", "floors") {
		t.Fatalf("bad tie-breaker or count across pages: %+v, %+v", first, second)
	}
	if r := send(t, server.base, call{method: http.MethodDelete, path: policyPath, token: server.token}); r.status != 204 {
		t.Fatalf("remove fixture policy: %s", r)
	}
	dashboardJSON[operator.Problem](t, server, request, 404)
}

func TestAccAdminDashboardPersonalView(t *testing.T) {
	dashboardDatabases(t, testDashboardPersonalView)
}

func testDashboardPersonalView(t *testing.T, s *site) {
	server := serve(t, s)
	dashboardSeedPlaces(t, server)
	session := signIn(t, server.base, [2]string{"admin@example.test", adminPassword})
	other := invite(t, server.base, server.token, "second-admin@example.test", "administrator")
	personRequest := call{method: http.MethodGet, path: dashboardViewPath, cookie: session}
	bearerRequest := call{method: http.MethodGet, path: dashboardViewPath, token: server.token}
	otherRequest := call{method: http.MethodGet, path: dashboardViewPath, cookie: other}
	defaultView := dashboardJSON[operator.AdminDashboardView](t, server, personRequest, 200)
	if defaultView.Version != 0 || defaultView.Columns != 2 || len(defaultView.Cards) < 2 || defaultView.Cards[0].CardId != "needsAttention" {
		t.Fatalf("first-person defaults: %+v", defaultView)
	}
	save := call{method: http.MethodPut, path: dashboardViewPath + "?basedOn=0", cookie: session, guard: true, body: dashboardViewBody}
	saved := dashboardJSON[operator.AdminDashboardView](t, server, save, 200)
	bearer := dashboardJSON[operator.AdminDashboardView](t, server, bearerRequest, 200)
	untouched := dashboardJSON[operator.AdminDashboardView](t, server, otherRequest, 200)
	if saved.Version != 1 || saved.Columns != 1 || !reflect.DeepEqual(bearer, saved) || !reflect.DeepEqual(untouched, defaultView) {
		t.Fatalf("same-person credential or owner isolation failure: %+v, %+v, %+v", saved, bearer, untouched)
	}

	start := make(chan struct{})
	results := make(chan int, 2)
	var wg sync.WaitGroup
	save.path = dashboardViewPath + "?basedOn=1"
	reset := call{method: http.MethodDelete, path: save.path, token: server.token}
	for _, req := range []call{save, reset} {
		wg.Go(func() {
			<-start
			results <- send(t, server.base, req).status
		})
	}
	close(start)
	wg.Wait()
	close(results)
	var statuses []int
	for status := range results {
		statuses = append(statuses, status)
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{200, 409}) {
		t.Fatalf("one writer must win the race: %v", statuses)
	}
	beforeRestart := dashboardJSON[operator.AdminDashboardView](t, server, bearerRequest, 200)
	if beforeRestart.Version != 2 {
		t.Fatalf("expected version 2 after race: %+v", beforeRestart)
	}
	server.stop()
	server = serveUnclaimed(t, s)
	if afterRestart := dashboardJSON[operator.AdminDashboardView](t, server, personRequest, 200); !reflect.DeepEqual(afterRestart, beforeRestart) {
		t.Fatalf("winning layout disappeared after restart: %+v and %+v", beforeRestart, afterRestart)
	}
	reset.path = dashboardViewPath + "?basedOn=2"
	resetView := dashboardJSON[operator.AdminDashboardView](t, server, reset, 200)
	defaultView.Version = 3
	if !reflect.DeepEqual(resetView, defaultView) {
		t.Fatalf("explicit reset did not restore defaults and advance generation: %+v", resetView)
	}
	server.stop()
	server = serveUnclaimed(t, s)
	if restored := dashboardJSON[operator.AdminDashboardView](t, server, bearerRequest, 200); !reflect.DeepEqual(restored, resetView) {
		t.Fatalf("reset did not persist after restart: %+v", restored)
	}
	untouched = dashboardJSON[operator.AdminDashboardView](t, server, otherRequest, 200)
	if untouched.Version != 0 || untouched.Columns != 2 {
		t.Fatalf("other person's view changed: %+v", untouched)
	}
}
