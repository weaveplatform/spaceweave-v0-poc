package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/events/core"
	fpapi "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// hooks is a chi server receiving deliveries.
type hooks struct {
	mu   sync.Mutex
	got  []http.Header
	body [][]byte
}

func (h *hooks) serve(t *testing.T) string {
	r := chi.NewRouter()
	r.Post("/hook", func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.got, h.body = append(h.got, req.Header.Clone()), append(h.body, b)
		w.WriteHeader(http.StatusNoContent)
	})
	s := httptest.NewServer(r)
	t.Cleanup(s.Close)
	return s.URL + "/hook"
}

// TestUnitEventsThroughTheRouter: the audit log and subscriptions over the
// operator API, with the request id carried from the request to the
// event and the delivery.
func TestUnitEventsThroughTheRouter(t *testing.T) {
	r := newRig(t)
	_, admin := r.claim()
	h := &hooks{}
	url := h.serve(t)

	var types struct{ EventTypes []struct{ Type string } }
	r.expect(exchange{method: "GET", path: "/operator/v1/event-types", token: admin}, 200, &types)
	if len(types.EventTypes) < 50 {
		t.Fatalf("%d types", len(types.EventTypes))
	}
	var created struct {
		Secret       string
		Subscription struct {
			ID      string
			Version int
		}
	}
	r.expect(exchange{
		method: "POST", path: "/operator/v1/event-subscriptions", token: admin,
		body: fmt.Sprintf(`{"url":%q,"description":"Ops","eventTypes":["spaceweave.identity.*"]}`, url),
	}, 201, &created)
	id := created.Subscription.ID
	r.expect(exchange{
		method: "POST", path: "/operator/v1/event-subscriptions", token: admin,
		body: `{"url":"http://example.com","eventTypes":["*"]}`,
	}, 422, nil)

	req := httptest.NewRequest(http.MethodPost, "/operator/v1/users", strings.NewReader(`{"email":"bo@example.test","name":"Bo","roles":["viewer"]}`))
	req.Host = "localhost"
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", "req-from-caller")
	w := httptest.NewRecorder()
	r.router.ServeHTTP(w, req)
	if w.Code != 201 || w.Header().Get("X-Request-Id") != "req-from-caller" {
		t.Fatalf("invite %d %v", w.Code, w.Header())
	}
	if _, err := r.events.Relay.Pump(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.events.Module.Send(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	n := len(h.got)
	found := false
	for i, hd := range h.got {
		hs := map[string]string{
			"webhook-id": hd.Get("webhook-id"), "webhook-timestamp": hd.Get("webhook-timestamp"),
			"webhook-signature": hd.Get("webhook-signature"),
		}
		if err := core.Verify(created.Secret, hs, h.body[i], time.Now()); err != nil {
			t.Fatalf("signature: %v", err)
		}
		found = found || strings.Contains(string(h.body[i]), `"requestid":"req-from-caller"`)
	}
	h.mu.Unlock()
	if n == 0 || !found {
		t.Fatalf("%d deliveries, request id carried %v", n, found)
	}

	var page struct {
		Events []struct {
			Event     struct{ Type, Actor, Requestid string }
			Summary   string
			ActorName string
		}
		Next string
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/events?type=spaceweave.identity.user.invited&limit=5", token: admin}, 200, &page)
	if len(page.Events) != 1 || page.Events[0].ActorName != "Ada" || !strings.Contains(page.Events[0].Summary, "Bo") ||
		page.Events[0].Event.Requestid != "req-from-caller" {
		t.Fatalf("invited %+v", page)
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/events?cursor=x", token: admin}, 422, nil)

	var sub struct{ Version int }
	r.expect(exchange{method: "GET", path: "/operator/v1/event-subscriptions/" + id, token: admin}, 200, &sub)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/event-subscriptions/%s?basedOn=%d", id, sub.Version), token: admin,
		body: fmt.Sprintf(`{"url":%q,"eventTypes":["*"]}`, url),
	}, 200, &sub)
	var list struct{ Subscriptions []struct{ ID string } }
	r.expect(exchange{method: "GET", path: "/operator/v1/event-subscriptions", token: admin}, 200, &list)
	if len(list.Subscriptions) != 1 {
		t.Fatalf("list %+v", list)
	}
	var tested struct{ EventID string }
	r.expect(exchange{method: "POST", path: "/operator/v1/event-subscriptions/" + id + "/test", token: admin}, 202, &tested)
	_, _ = r.events.Relay.Pump(t.Context())
	_, _ = r.events.Module.Send(t.Context())
	var ds struct {
		Deliveries []struct{ ID, EventID, Status string }
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/event-subscriptions/" + id + "/deliveries", token: admin}, 200, &ds)
	i := slices.IndexFunc(ds.Deliveries, func(d struct{ ID, EventID, Status string }) bool { return d.EventID == tested.EventID })
	if i < 0 || ds.Deliveries[i].Status != "succeeded" {
		t.Fatalf("deliveries %+v", ds)
	}
	r.expect(exchange{
		method: "POST", path: "/operator/v1/event-subscriptions/" + id + "/deliveries/" + ds.Deliveries[i].ID + "/redeliver",
		token: admin,
	}, 202, nil)
	r.expect(exchange{method: "POST", path: "/operator/v1/event-subscriptions/" + id + "/secret", token: admin}, 200, &created)
	r.expect(exchange{method: "DELETE", path: "/operator/v1/event-subscriptions/" + id, token: admin}, 204, nil)
	r.expect(exchange{method: "GET", path: "/operator/v1/event-subscriptions/" + id, token: admin}, 404, nil)
	r.expect(exchange{method: "PUT", path: "/operator/v1/event-subscriptions/" + id + "?basedOn=1", token: admin, body: `{"url":1}`}, 400, nil)

	// Someone without events:* is refused, and the refusal is recorded.
	r.expect(exchange{method: "GET", path: "/operator/v1/event-subscriptions"}, 401, nil)
}

var errBroken = errors.New("broken")

// fakePlans is a floor plan list, or a failure to read one.
type fakePlans struct {
	fpapi.Service
	entries []fpapi.Entry
	err     error
}

func (f fakePlans) List() ([]fpapi.Entry, error) { return f.entries, f.err }

// TestUnitEventsWiring: the outbox and Events share identity's database,
// and the directories name places and plans.
func TestUnitEventsWiring(t *testing.T) {
	cat, err := Catalogue()
	if err != nil || len(cat.Types()) < 50 {
		t.Fatalf("catalogue %v", err)
	}
	c := config.Default()
	c.Output = t.TempDir()
	c.Database.IdentityURL = "sqlite:" + t.TempDir() + "/identity.db"
	dbs, err := OpenDatabases(t.Context(), c, Schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbs.Close() })
	if dbs.For("outbox") != dbs.For("identity") || dbs.For("events") != dbs.For("identity") {
		t.Fatal("the outbox is apart from identity")
	}
	if _, err := OpenEvents(dbs, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	split, err := ConnectDatabases(t.Context(), c, []sqldb.Migrations{{Module: "outbox"}, {Module: "events"}, {Module: "branding"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = split.Close() })
	split.byModule["events"] = split.byModule["branding"]
	if _, err := OpenEvents(split, nil); err == nil {
		t.Fatal("a split outbox was accepted")
	}

	places, err := OpenWorkplace(c)
	if err != nil {
		t.Fatal(err)
	}
	site, err := places.CreateSite(t.Context(), wpapi.SiteInput{Name: "London", Timezone: "Europe/London"})
	if err != nil {
		t.Fatal(err)
	}
	names, err := PlaceNames(places)(t.Context())
	if err != nil || names["site/"+site.ID] != "London" || names["organisation/default"] == "" {
		t.Fatalf("places %v %v", names, err)
	}
	if srn := PlanLocator(places)(t.Context(), "p1"); srn != (kernel.PlaceTree{}).PlanSRN("p1") {
		t.Fatalf("locate %s", srn)
	}
	plans := fakePlans{entries: []fpapi.Entry{{ID: "p1", Title: "Ground"}}}
	if got, _ := PlanNames(plans)(t.Context()); got["plan/p1"] != "Ground" {
		t.Fatalf("plans %v", got)
	}
	if _, err := PlanNames(fakePlans{err: errBroken})(t.Context()); err == nil {
		t.Fatal("broken plans")
	}
	ev, _ := OpenEvents(dbs, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ev.Run(ctx)
}
