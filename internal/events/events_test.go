package events_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/events"
	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/events/core"
	"github.com/weaveplatform/spaceweave/internal/events/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb/sqldbtest"
)

type placed struct {
	Site string `json:"site"`
}

var siteMade = kernel.DefineEvent("places", "site", "created", 1, "A site was created",
	func(n kernel.Names, e kernel.Event, d placed) string {
		return n.Actor(e.Actor) + " created " + n.Ref("site", d.Site)
	})

// receiver is a chi server standing in for a subscriber's endpoint: it
// answers with status and keeps what it was sent.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	got    []received
}

type received struct {
	headers map[string]string
	body    []byte
}

func newReceiver(t *testing.T) *receiver {
	rc := &receiver{status: http.StatusNoContent}
	r := chi.NewRouter()
	r.Post("/hook", func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		rc.mu.Lock()
		defer rc.mu.Unlock()
		h := map[string]string{}
		for _, k := range []string{"webhook-id", "webhook-timestamp", "webhook-signature", "Content-Type"} {
			h[k] = req.Header.Get(k)
		}
		rc.got = append(rc.got, received{h, b})
		w.WriteHeader(rc.status)
		if rc.status >= 300 {
			_, _ = io.WriteString(w, "not today")
		}
	})
	rc.Server = httptest.NewServer(r)
	t.Cleanup(rc.Close)
	return rc
}

func (rc *receiver) answer(status int) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.status = status
}

func (rc *receiver) take() []received {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	out := rc.got
	rc.got = nil
	return out
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// allow lets every request through.
type allow struct{}

func (allow) Authorize(context.Context, kernel.Action, kernel.SRN) (kernel.Decision, error) {
	return kernel.Decision{Outcome: kernel.Allowed}, nil
}

func (allow) Places(context.Context) (kernel.PlaceTree, error) { return kernel.PlaceTree{}, nil }

type kit struct {
	db     *sqldb.DB
	m      *events.Module
	st     *store.Store
	out    *outbox.Store
	pub    *outbox.Publisher
	relay  *outbox.Relay
	clock  *clock
	rc     *receiver
	admin  context.Context
	others context.Context
}

func newKit(t *testing.T, url string) *kit {
	t.Helper()
	db, err := sqldb.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, m := range []sqldb.Migrations{outbox.Migrations(), store.Migrations()} {
		if _, err := db.Migrate(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"event_subscriptions", "events"} { // one Postgres database per run
		if _, err := db.Exec(t.Context(), "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	k := &kit{db: db, st: store.New(db), out: outbox.NewStore(db), clock: &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	k.pub = outbox.NewPublisher(k.out, k.clock.Now, nil, nil)
	cat, err := kernel.NewEventCatalogue(api.EventTypes(), []kernel.EventType{siteMade.EventType})
	if err != nil {
		t.Fatal(err)
	}
	k.m, err = events.New(events.Deps{
		Store: k.st, Outbox: k.out, Publisher: k.pub, Catalogue: cat, Now: k.clock.Now,
		Directories: []api.Directory{func(context.Context) (map[string]string, error) {
			return map[string]string{"user/u1": "Sam", "site/hq": "Head office"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	k.relay = outbox.NewRelay(k.out, time.Hour, k.clock.Now, nil, k.m.Handler())
	k.rc = newReceiver(t)
	who := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "u1", Kind: kernel.KindUser, Via: kernel.ViaSession})
	k.admin = kernel.WithAuthorizer(who, allow{})
	k.others = who // no authorizer: every request refused
	return k
}

// deliver relays what is pending and sends what is due.
func (k *kit) deliver(t *testing.T) {
	t.Helper()
	if _, err := k.relay.Pump(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.Send(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestUnitEventsSQLite(t *testing.T) {
	suite(t, func(t *testing.T) *kit { return newKit(t, "sqlite:"+sqldb.Memory) })
}

func TestAccEventsPostgres(t *testing.T) {
	url := sqldbtest.Postgres(t)
	suite(t, func(t *testing.T) *kit { return newKit(t, url) })
}

func suite(t *testing.T, newOne func(*testing.T) *kit) {
	for name, fn := range map[string]func(*testing.T, *kit){
		"deliver, sign and redeliver":    testDeliver,
		"subscriptions":                  testSubscriptions,
		"a failing endpoint is disabled": testFailing,
		"the audit log":                  testAuditLog,
		"refused":                        testRefused,
	} {
		t.Run(name, func(t *testing.T) { fn(t, newOne(t)) })
	}
}

func testDeliver(t *testing.T, k *kit) {
	issued, err := k.m.CreateSubscription(k.admin, api.SubscriptionInput{
		URL: k.rc.URL + "/hook", Description: "Facilities", EventTypes: []string{"spaceweave.places.*"},
	})
	if err != nil || !strings.HasPrefix(issued.Secret, core.SecretPrefix) || !issued.Subscription.Enabled ||
		issued.Subscription.SecretHint != core.Hint(issued.Secret) || issued.Subscription.Version != 1 {
		t.Fatalf("create %+v %v", issued, err)
	}
	id := issued.Subscription.ID
	// Its own created event is not a places event, so isn't sent.
	k.deliver(t)
	if got := k.rc.take(); len(got) != 0 {
		t.Fatalf("sent %d", len(got))
	}
	if err := k.pub.Publish(k.admin, siteMade.Draft("srn:spaceweave:places::site/hq", placed{Site: "hq"})); err != nil {
		t.Fatal(err)
	}
	k.deliver(t)
	got := k.rc.take()
	if len(got) != 1 {
		t.Fatalf("sent %d", len(got))
	}
	if err := core.Verify(issued.Secret, got[0].headers, got[0].body, k.clock.Now()); err != nil {
		t.Fatalf("signature: %v %v", err, got[0].headers)
	}
	var e kernel.Event
	if err := json.Unmarshal(got[0].body, &e); err != nil || e.ID != got[0].headers["webhook-id"] || e.Type != siteMade.Type ||
		e.Actor != "user/u1" || e.Sequence == 0 || got[0].headers["Content-Type"] != "application/json" {
		t.Fatalf("body %s %v", got[0].body, err)
	}
	ds, err := k.m.Deliveries(k.admin, id)
	if err != nil || len(ds) != 1 || ds[0].Status != api.DeliverySucceeded || ds[0].Attempts != 1 ||
		len(ds[0].AttemptLog) != 1 || *ds[0].AttemptLog[0].Status != http.StatusNoContent || ds[0].NextAttemptAt != nil {
		t.Fatalf("deliveries %+v %v", ds, err)
	}
	// The relay handing the same event on again queues nothing new.
	if err := k.m.Handler().Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if ds, _ := k.m.Deliveries(k.admin, id); len(ds) != 1 {
		t.Fatalf("duplicate delivery: %d", len(ds))
	}
	// A failing receiver: the attempt is logged with its answer and retried.
	k.clock.advance(time.Second)
	if err := k.pub.Publish(k.admin, siteMade.Draft("srn:spaceweave:places::site/hq", placed{Site: "hq"})); err != nil {
		t.Fatal(err)
	}
	k.rc.answer(http.StatusInternalServerError)
	k.deliver(t)
	ds, _ = k.m.Deliveries(k.admin, id)
	if ds[0].Status != api.DeliveryRetrying || ds[0].NextAttemptAt == nil || !strings.Contains(ds[0].AttemptLog[0].Error, "500: not today") {
		t.Fatalf("failing %+v", ds[0])
	}
	if s, _ := k.m.Subscription(k.admin, id); s.FailingSince == nil {
		t.Fatal("not failing")
	}
	k.rc.take()
	// Recovered: redelivering sends it now, and it succeeds.
	k.rc.answer(http.StatusOK)
	d, err := k.m.Redeliver(k.admin, id, ds[0].ID)
	if err != nil || d.Status != api.DeliveryRetrying {
		t.Fatalf("redeliver %+v %v", d, err)
	}
	if _, err := k.m.Send(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := k.rc.take(); len(got) != 1 {
		t.Fatalf("redelivered %d", len(got))
	}
	ds, _ = k.m.Deliveries(k.admin, id)
	if ds[0].Status != api.DeliverySucceeded || len(ds[0].AttemptLog) != 2 {
		t.Fatalf("after redelivery %+v", ds[0])
	}
	if s, _ := k.m.Subscription(k.admin, id); s.FailingSince != nil {
		t.Fatal("still failing")
	}
	if _, err := k.m.Redeliver(k.admin, id, "dlv_nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("redeliver nothing: %v", err)
	}
	// Rotation: both secrets sign for the overlap, then only the new one.
	rotated, err := k.m.RotateSecret(k.admin, id)
	if err != nil || rotated.Secret == issued.Secret || rotated.Subscription.PreviousSecretExpiresAt == nil {
		t.Fatalf("rotate %+v %v", rotated, err)
	}
	_ = k.pub.Publish(k.admin, siteMade.Draft("", placed{Site: "hq"}))
	k.deliver(t)
	got = k.rc.take()
	if len(got) != 1 || core.Verify(issued.Secret, got[0].headers, got[0].body, k.clock.Now()) != nil ||
		core.Verify(rotated.Secret, got[0].headers, got[0].body, k.clock.Now()) != nil {
		t.Fatalf("rotated %+v", got)
	}
	k.clock.advance(core.SecretOverlap + time.Minute)
	_ = k.pub.Publish(k.admin, siteMade.Draft("", placed{Site: "hq"}))
	k.deliver(t)
	got = k.rc.take()
	if len(got) != 1 || core.Verify(issued.Secret, got[0].headers, got[0].body, k.clock.Now()) == nil {
		t.Fatalf("old secret still signs %+v", got)
	}
	// A test event goes to the subscription tested only, whatever its types.
	other, _ := k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: k.rc.URL + "/hook", EventTypes: []string{"*"}})
	k.deliver(t)
	k.rc.take()
	eventID, err := k.m.Test(k.admin, id)
	if err != nil {
		t.Fatal(err)
	}
	k.deliver(t)
	got = k.rc.take()
	if len(got) != 1 || got[0].headers["webhook-id"] != eventID {
		t.Fatalf("test sent %d", len(got))
	}
	if ds, _ := k.m.Deliveries(k.admin, other.Subscription.ID); len(ds) != 1 {
		t.Fatalf("the other subscription got the test: %d", len(ds))
	}
	if _, err := k.m.Test(k.admin, "sub_nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("test nothing: %v", err)
	}
	if _, err := k.m.Deliveries(k.admin, "sub_nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("deliveries of nothing: %v", err)
	}
}

func testSubscriptions(t *testing.T, k *kit) {
	for name, in := range map[string]api.SubscriptionInput{
		"no types": {URL: "https://example.com/h"},
		"bad url":  {URL: "http://example.com/h", EventTypes: []string{"*"}},
	} {
		if _, err := k.m.CreateSubscription(k.admin, in); !errors.Is(err, kernel.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	off := false
	a, err := k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: "https://example.com/a", EventTypes: []string{"*"}, Enabled: &off})
	if err != nil || a.Subscription.Enabled {
		t.Fatalf("create off %+v %v", a, err)
	}
	list, err := k.m.Subscriptions(k.admin)
	if err != nil || len(list) != 1 || list[0].ID != a.Subscription.ID {
		t.Fatalf("list %+v %v", list, err)
	}
	in := api.SubscriptionInput{URL: "https://example.com/b", Description: "B", EventTypes: []string{"spaceweave.events.*"}}
	s, err := k.m.UpdateSubscription(k.admin, a.Subscription.ID, 1, in)
	if err != nil || s.Version != 2 || !s.Enabled || s.URL != in.URL || s.Description != "B" {
		t.Fatalf("update %+v %v", s, err)
	}
	if _, err := k.m.UpdateSubscription(k.admin, a.Subscription.ID, 1, in); !errors.Is(err, kernel.ErrStale) {
		t.Fatalf("stale %v", err)
	}
	if _, err := k.m.UpdateSubscription(k.admin, "sub_nope", 1, in); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("update nothing %v", err)
	}
	if _, err := k.m.UpdateSubscription(k.admin, a.Subscription.ID, 2, api.SubscriptionInput{}); !errors.Is(err, kernel.ErrInvalid) {
		t.Fatalf("update invalid %v", err)
	}
	evs, _, _ := k.out.Query(t.Context(), outbox.Filter{Type: api.EventSubscriptionUpdated.Type})
	var changed api.SubscriptionChanged
	if len(evs) != 1 || json.Unmarshal(evs[0].Data, &changed) != nil || *changed.URL != in.URL ||
		*changed.Previous.URL != "https://example.com/a" || !*changed.Enabled || *changed.Previous.Enabled {
		t.Fatalf("updated event %s", evs[0].Data)
	}
	types, err := k.m.EventTypes(k.admin)
	if err != nil || len(types) != len(api.EventTypes())+1 {
		t.Fatalf("types %d %v", len(types), err)
	}
	if err := k.m.DeleteSubscription(k.admin, a.Subscription.ID); err != nil {
		t.Fatal(err)
	}
	if err := k.m.DeleteSubscription(k.admin, a.Subscription.ID); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("delete twice %v", err)
	}
	if _, err := k.m.Subscription(k.admin, a.Subscription.ID); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("get deleted %v", err)
	}
	if _, err := k.m.RotateSecret(k.admin, a.Subscription.ID); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("rotate deleted %v", err)
	}
	if evs, _, _ := k.out.Query(t.Context(), outbox.Filter{Type: "spaceweave.events.subscription"}); len(evs) != 3 {
		t.Fatalf("%d subscription events", len(evs))
	}
}

func testFailing(t *testing.T, k *kit) {
	issued, _ := k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: k.rc.URL + "/hook", EventTypes: []string{"spaceweave.places.*"}})
	id := issued.Subscription.ID
	k.rc.answer(http.StatusServiceUnavailable)
	_ = k.pub.Publish(k.admin, siteMade.Draft("", placed{Site: "hq"}))
	k.deliver(t)
	// Every retry fails for the whole window; then the delivery has failed
	// and the subscription is turned off, which is itself an event.
	for range 40 {
		k.clock.advance(3 * time.Hour)
		if _, err := k.m.Send(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := k.m.Subscription(k.admin, id)
	if s.Enabled || s.DisabledReason != api.DisabledFailing {
		t.Fatalf("still on %+v", s)
	}
	ds, _ := k.m.Deliveries(k.admin, id)
	if ds[0].Status != api.DeliveryFailed || ds[0].NextAttemptAt != nil {
		t.Fatalf("delivery %+v", ds[0])
	}
	evs, _, _ := k.out.Query(t.Context(), outbox.Filter{Type: api.EventSubscriptionDisabled.Type})
	if len(evs) != 1 || evs[0].Actor != kernel.ActorSystem {
		t.Fatalf("disabled events %+v", evs)
	}
	// Turned on again, it starts afresh.
	on := true
	s, err := k.m.UpdateSubscription(k.admin, id, s.Version, api.SubscriptionInput{URL: s.URL, EventTypes: s.EventTypes, Enabled: &on})
	if err != nil || !s.Enabled || s.DisabledReason != "" || s.FailingSince != nil {
		t.Fatalf("on again %+v %v", s, err)
	}
}

func testAuditLog(t *testing.T, k *kit) {
	_ = k.pub.Publish(k.admin, siteMade.Draft("srn:spaceweave:places::site/hq", placed{Site: "hq"}))
	_, _ = k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: "https://example.com/h", Description: "Ops", EventTypes: []string{"*"}})
	page, err := k.m.Events(k.admin, api.Query{Limit: 1})
	if err != nil || len(page.Events) != 1 || page.Next == "" {
		t.Fatalf("page %+v %v", page, err)
	}
	it := page.Events[0]
	if it.Summary != "Sam started sending events to Ops" || it.ActorName != "Sam" || it.Area != "events" || it.SubjectName != "Ops" {
		t.Fatalf("item %+v", it)
	}
	page, err = k.m.Events(k.admin, api.Query{Cursor: page.Next})
	if err != nil || len(page.Events) != 1 || page.Next != "" || page.Events[0].Summary != "Sam created Head office" {
		t.Fatalf("next page %+v %v", page, err)
	}
	if _, err := k.m.Events(k.admin, api.Query{Cursor: "nope"}); !errors.Is(err, kernel.ErrInvalid) {
		t.Fatalf("bad cursor %v", err)
	}
	if page, _ := k.m.Events(k.admin, api.Query{Type: "spaceweave.places"}); len(page.Events) != 1 {
		t.Fatalf("by type %d", len(page.Events))
	}
}

func testRefused(t *testing.T, k *kit) {
	in := api.SubscriptionInput{URL: "https://example.com/h", EventTypes: []string{"*"}}
	for name, call := range map[string]func(context.Context) error{
		"events":     func(c context.Context) error { _, err := k.m.Events(c, api.Query{}); return err },
		"types":      func(c context.Context) error { _, err := k.m.EventTypes(c); return err },
		"list":       func(c context.Context) error { _, err := k.m.Subscriptions(c); return err },
		"get":        func(c context.Context) error { _, err := k.m.Subscription(c, "x"); return err },
		"create":     func(c context.Context) error { _, err := k.m.CreateSubscription(c, in); return err },
		"update":     func(c context.Context) error { _, err := k.m.UpdateSubscription(c, "x", 1, in); return err },
		"delete":     func(c context.Context) error { return k.m.DeleteSubscription(c, "x") },
		"rotate":     func(c context.Context) error { _, err := k.m.RotateSecret(c, "x"); return err },
		"test":       func(c context.Context) error { _, err := k.m.Test(c, "x"); return err },
		"deliveries": func(c context.Context) error { _, err := k.m.Deliveries(c, "x"); return err },
		"redeliver":  func(c context.Context) error { _, err := k.m.Redeliver(c, "x", "y"); return err },
	} {
		if err := call(k.others); !errors.Is(err, kernel.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUnitNewAndRun(t *testing.T) {
	if _, err := events.New(events.Deps{}); !errors.Is(err, events.ErrDeps) {
		t.Fatal(err)
	}
	k := newKit(t, "sqlite:"+sqldb.Memory)
	k.m.Wake()
	k.m.Wake()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { k.m.Run(ctx, time.Hour); close(done) }()
	cancel()
	<-done
}

// TestUnitUnreachable: a receiver that can't be reached is logged as such.
func TestUnitUnreachable(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	issued, _ := k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: k.rc.URL + "/hook", EventTypes: []string{"*"}})
	k.rc.Close()
	k.deliver(t)
	ds, _ := k.m.Deliveries(k.admin, issued.Subscription.ID)
	if len(ds) != 1 || !strings.Contains(ds[0].AttemptLog[0].Error, "couldn't reach the receiver") || ds[0].AttemptLog[0].Status != nil {
		t.Fatalf("%+v", ds)
	}
}

// TestUnitBrokenDatabase: with the database gone, every call says so
// rather than answering with nothing.
func TestUnitBrokenDatabase(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	issued, err := k.m.CreateSubscription(k.admin, api.SubscriptionInput{URL: k.rc.URL + "/hook", EventTypes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	id := issued.Subscription.ID
	_ = k.db.Close()
	in := api.SubscriptionInput{URL: "https://example.com/h", EventTypes: []string{"*"}}
	for name, call := range map[string]func() error{
		"events":     func() error { _, err := k.m.Events(k.admin, api.Query{}); return err },
		"list":       func() error { _, err := k.m.Subscriptions(k.admin); return err },
		"create":     func() error { _, err := k.m.CreateSubscription(k.admin, in); return err },
		"update":     func() error { _, err := k.m.UpdateSubscription(k.admin, id, 1, in); return err },
		"delete":     func() error { return k.m.DeleteSubscription(k.admin, id) },
		"rotate":     func() error { _, err := k.m.RotateSecret(k.admin, id); return err },
		"test":       func() error { _, err := k.m.Test(k.admin, id); return err },
		"deliveries": func() error { _, err := k.m.Deliveries(k.admin, id); return err },
		"redeliver":  func() error { _, err := k.m.Redeliver(k.admin, id, "d"); return err },
		"send":       func() error { _, err := k.m.Send(t.Context()); return err },
		"queue":      func() error { return k.m.Handler().Handle(t.Context(), kernel.Event{Type: siteMade.Type}) },
	} {
		if call() == nil {
			t.Errorf("%s on a closed database", name)
		}
	}
}
