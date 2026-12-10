package store_test

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitDashboardViewVersionAndOwnership(t *testing.T) {
	ctx := t.Context()
	url := "sqlite:" + filepath.Join(t.TempDir(), "people.db")
	db, err := sqldb.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, store.Migrations()); err != nil {
		t.Fatal(err)
	}
	st := store.New(db)
	for _, id := range []string{"one", "two"} {
		u := api.User{ID: id, Email: id + "@example.test", Name: id, Status: api.StatusActive, Source: api.SourceLocal}
		if err := st.CreateUser(ctx, store.UserRecord{User: u}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	version, layout, err := st.DashboardView(ctx, "one")
	if err != nil || version != 0 || layout != nil {
		t.Fatalf("first read: %d, %s, %v", version, layout, err)
	}
	var rows int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM identity_dashboard_views").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("first read inserted a row: %d, %v", rows, err)
	}
	race := func(basedOn int, left, right []byte) {
		t.Helper()
		var wg sync.WaitGroup
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, layout := range [][]byte{left, right} {
			wg.Go(func() {
				<-start
				version, err := st.SaveDashboardView(ctx, "one", basedOn, layout)
				if err == nil && version != basedOn+1 {
					t.Errorf("version after race: %d", version)
				}
				results <- err
			})
		}
		close(start)
		wg.Wait()
		close(results)
		var success, stale int
		for err := range results {
			switch {
			case err == nil:
				success++
			case errors.Is(err, api.ErrStale):
				stale++
			default:
				t.Errorf("unexpected race error: %v", err)
			}
		}
		if success != 1 || stale != 1 {
			t.Fatalf("expected one winner and one stale write, got %d and %d", success, stale)
		}
	}
	race(0, []byte("{}"), []byte("{ }"))
	race(1, []byte("{}"), nil)
	if version, err := st.SaveDashboardView(ctx, "one", 2, nil); err != nil || version != 3 {
		t.Fatalf("reset: %d, %v", version, err)
	}
	if version, err := st.SaveDashboardView(ctx, "two", 0, []byte("{}")); err != nil || version != 1 {
		t.Fatalf("independent second person: %d, %v", version, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqldb.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	st = store.New(reopened)
	if version, layout, err := st.DashboardView(ctx, "one"); err != nil || version != 3 || layout != nil {
		t.Fatalf("reset generation after reopen: %d, %s, %v", version, layout, err)
	}
	if version, layout, err := st.DashboardView(ctx, "two"); err != nil || version != 1 || string(layout) != "{}" {
		t.Fatalf("second person after reopen: %d, %s, %v", version, layout, err)
	}
}
