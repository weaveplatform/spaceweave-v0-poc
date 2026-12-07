package outbox_test

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb/sqldbtest"
)

type noted struct {
	Note string `json:"note"`
}

var (
	madeEvent = kernel.DefineEvent("test", "thing", "made", 1, "made",
		func(kernel.Names, kernel.Event, noted) string { return "" })
	keptEvent = kernel.DefineEvent("test", "thing_kept", "made", 1, "kept",
		func(kernel.Names, kernel.Event, noted) string { return "" })
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func open(t *testing.T, url string) (*sqldb.DB, *outbox.Store) {
	t.Helper()
	db, err := sqldb.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(t.Context(), outbox.Migrations()); err != nil {
		t.Fatal(err)
	}
	// Postgres is one database for the whole run.
	if _, err := db.Exec(t.Context(), "DELETE FROM events"); err != nil {
		t.Fatal(err)
	}
	return db, outbox.NewStore(db)
}

func TestUnitOutboxSQLite(t *testing.T) { suite(t, "sqlite:"+sqldb.Memory) }

func TestAccOutboxPostgres(t *testing.T) { suite(t, sqldbtest.Postgres(t)) }

func suite(t *testing.T, url string) {
	t.Run("publish, query and page", func(t *testing.T) { testPublish(t, url) })
	t.Run("a rolled back change has no event", func(t *testing.T) { testRollback(t, url) })
	t.Run("relay", func(t *testing.T) { testRelay(t, url) })
}

func testPublish(t *testing.T, url string) {
	db, st := open(t, url)
	if db != st.DB() {
		t.Fatal("db")
	}
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	woken := 0
	p := outbox.NewPublisher(st, c.Now, nil, func() { woken++ })
	if err := p.Publish(t.Context()); err != nil || woken != 0 {
		t.Fatalf("nothing: %v %d", err, woken)
	}
	user := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "u1", Kind: kernel.KindUser, Via: kernel.ViaSession})
	user = kernel.WithRequest(user, kernel.Request{ID: "req_1", SourceIP: "10.0.0.1"})
	if err := p.Publish(user, madeEvent.Draft("srn:spaceweave:test::thing/a", noted{Note: "first"})); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(time.Minute)
	sys := keptEvent.Draft("srn:spaceweave:test::thing/b", noted{Note: "second"})
	sys.ID, sys.Actor, sys.AuthMethod = "fixed-id", "sso/entra", "sso"
	if err := p.Publish(t.Context(), sys, madeEvent.Draft("srn:spaceweave:test::other/c", noted{})); err != nil {
		t.Fatal(err)
	}
	if woken != 2 {
		t.Fatalf("woken %d", woken)
	}
	all, next, err := st.Query(t.Context(), outbox.Filter{})
	if err != nil || len(all) != 3 || next != 0 {
		t.Fatalf("all %d %d %v", len(all), next, err)
	}
	first := all[2]
	if first.Actor != "user/u1" || first.AuthMethod != "session" || first.RequestID != "req_1" || first.SourceIP != "10.0.0.1" ||
		first.SpecVersion != "1.0" || first.DataContentType != "application/json" || first.Source != "/test" ||
		string(first.Data) != `{"note":"first"}` || !first.Time.Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("first %+v", first)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(first.ID) {
		t.Fatalf("id %s", first.ID)
	}
	if all[0].Sequence <= all[1].Sequence || all[1].Sequence <= first.Sequence {
		t.Fatalf("sequence %d %d %d", all[0].Sequence, all[1].Sequence, first.Sequence)
	}
	if all[1].ID != "fixed-id" || all[1].Actor != "sso/entra" || all[1].AuthMethod != "sso" ||
		all[0].Actor != kernel.ActorSystem || all[0].AuthMethod != kernel.AuthSystem {
		t.Fatalf("system %+v %+v", all[1], all[0])
	}
	if got, err := st.Get(t.Context(), "fixed-id"); err != nil || got.Sequence != all[1].Sequence {
		t.Fatalf("get %+v %v", got, err)
	}
	if _, err := st.Get(t.Context(), "nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("get nope %v", err)
	}
	for name, c := range map[string]struct {
		f    outbox.Filter
		want int
	}{
		"area":            {outbox.Filter{Type: "spaceweave.test"}, 3},
		"area dot star":   {outbox.Filter{Type: "spaceweave.test.*"}, 3},
		"object":          {outbox.Filter{Type: "spaceweave.test.thing"}, 2}, // not thing_kept
		"exact":           {outbox.Filter{Type: madeEvent.Type}, 2},
		"actor":           {outbox.Filter{Actor: "user/u1"}, 1},
		"subject":         {outbox.Filter{Subject: "srn:spaceweave:test::thing/"}, 2},
		"since":           {outbox.Filter{Since: time.Date(2026, 12, 1, 9, 0, 30, 0, time.UTC)}, 2},
		"until":           {outbox.Filter{Until: time.Date(2026, 12, 1, 9, 0, 30, 0, time.UTC)}, 1},
		"before the last": {outbox.Filter{Before: all[0].Sequence}, 2},
	} {
		got, _, err := st.Query(t.Context(), c.f)
		if err != nil || len(got) != c.want {
			t.Errorf("%s: %d %v", name, len(got), err)
		}
	}
	page, next, err := st.Query(t.Context(), outbox.Filter{Limit: 1})
	if err != nil || len(page) != 1 || next != page[0].Sequence {
		t.Fatalf("page %d %d %v", len(page), next, err)
	}
	if n, err := outbox.ParseCursor(outbox.Cursor(next)); err != nil || n != next {
		t.Fatalf("cursor %d %v", n, err)
	}
	if n, err := outbox.ParseCursor(""); err != nil || n != 0 {
		t.Fatal("empty cursor")
	}
	for _, bad := range []string{"x", "0", "-3"} {
		if _, err := outbox.ParseCursor(bad); !errors.Is(err, outbox.ErrCursor) {
			t.Errorf("cursor %q: %v", bad, err)
		}
	}
	if err := p.Publish(t.Context(), kernel.Draft{}); !errors.Is(err, outbox.ErrDraft) {
		t.Fatalf("empty draft %v", err)
	}
	if err := p.Publish(t.Context(), kernel.Draft{Type: "t", Source: "/s", Data: make(chan int)}); !errors.Is(err, outbox.ErrDraft) {
		t.Fatalf("unencodable %v", err)
	}
	dup := madeEvent.Draft("", noted{})
	dup.ID = "fixed-id"
	if err := p.Publish(t.Context(), dup); err == nil {
		t.Fatal("a duplicate id was written")
	}
	if err := outbox.NewPublisher(st, c.Now, bytes.NewReader(nil), nil).Publish(t.Context(), madeEvent.Draft("", noted{})); err == nil {
		t.Fatal("no randomness, yet an id")
	}
}

func testRollback(t *testing.T, url string) {
	db, st := open(t, url)
	if _, err := db.Exec(t.Context(), "CREATE TABLE things (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(context.WithoutCancel(t.Context()), "DROP TABLE things") })
	p := outbox.NewPublisher(st, nil, nil, nil)
	boom := errors.New("boom")
	err := db.Tx(t.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, "INSERT INTO things (id) VALUES ('a')"); err != nil {
			return err
		}
		if err := p.Publish(ctx, madeEvent.Draft("", noted{Note: "rolled back"})); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if evs, _, _ := st.Query(t.Context(), outbox.Filter{}); len(evs) != 0 {
		t.Fatalf("the event of a rolled back change was kept: %+v", evs)
	}
	err = db.Tx(t.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, "INSERT INTO things (id) VALUES ('b')"); err != nil {
			return err
		}
		return p.Publish(ctx, madeEvent.Draft("", noted{Note: "kept"}))
	})
	if evs, _, _ := st.Query(t.Context(), outbox.Filter{}); err != nil || len(evs) != 1 || !strings.Contains(string(evs[0].Data), "kept") {
		t.Fatalf("committed %+v %v", evs, err)
	}
}

func testRelay(t *testing.T, url string) {
	_, st := open(t, url)
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	p := outbox.NewPublisher(st, c.Now, nil, nil)
	for range 3 {
		if err := p.Publish(t.Context(), madeEvent.Draft("", noted{})); err != nil {
			t.Fatal(err)
		}
	}
	var seen []int64
	failing := true
	r := outbox.NewRelay(st, time.Hour, c.Now, nil,
		outbox.Handler{Name: "ok", Handle: func(_ context.Context, e kernel.Event) error {
			seen = append(seen, e.Sequence)
			return nil
		}},
		outbox.Handler{Name: "flaky", Handle: func(_ context.Context, e kernel.Event) error {
			if failing && len(seen) == 2 {
				return errors.New("down")
			}
			return nil
		}})
	n, err := r.Pump(t.Context())
	if err != nil || n != 3 || len(seen) != 3 {
		t.Fatalf("pump %d %v %v", n, err, seen)
	}
	// The failed one waits its backoff, then goes again, to every handler:
	// delivery is at least once.
	if n, _ := r.Pump(t.Context()); n != 0 {
		t.Fatalf("again before the backoff: %d", n)
	}
	failing = false
	c.now = c.now.Add(outbox.RelayBackoff(1))
	if n, err := r.Pump(t.Context()); err != nil || n != 1 || seen[3] != seen[1] {
		t.Fatalf("retry %d %v %v", n, err, seen)
	}
	if n, _ := r.Pump(t.Context()); n != 0 {
		t.Fatalf("dispatched twice: %d", n)
	}
	r.Wake()
	r.Wake()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	cancel()
	<-done
	if outbox.RelayBackoff(0) != time.Second || outbox.RelayBackoff(3) != 4*time.Second ||
		outbox.RelayBackoff(13) != time.Hour || outbox.RelayBackoff(12) != 2048*time.Second {
		t.Fatal("backoff")
	}
}

func TestUnitNewID(t *testing.T) {
	at := time.UnixMilli(0x0123456789ab)
	id, err := outbox.NewID(at, bytes.NewReader(bytes.Repeat([]byte{0xff}, 10)))
	if err != nil || id != "01234567-89ab-7fff-bfff-ffffffffffff" {
		t.Fatalf("%s %v", id, err)
	}
}
