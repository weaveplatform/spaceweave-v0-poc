package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/events/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitStore(t *testing.T) {
	db, err := sqldb.Open(t.Context(), "sqlite:"+sqldb.Memory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(t.Context(), store.Migrations()); err != nil {
		t.Fatal(err)
	}
	st := store.New(db)
	ctx := t.Context()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	r := store.Record{Subscription: api.Subscription{ID: "sub_1", URL: "https://x", EventTypes: []string{"*"}, CreatedAt: now, UpdatedAt: now}, Secret: "s"}
	if err := st.CreateSubscription(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSubscription(ctx, r, 7); !errors.Is(err, kernel.ErrStale) {
		t.Fatalf("stale %v", err)
	}
	r.ID = "sub_nope"
	if err := st.SaveSubscription(ctx, r, 1); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("save nothing %v", err)
	}
	if err := st.DeleteSubscription(ctx, "sub_nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("delete nothing %v", err)
	}
	if _, err := st.Delivery(ctx, "sub_1", "dlv_nope"); !errors.Is(err, kernel.ErrNotFound) {
		t.Fatalf("delivery nothing %v", err)
	}
	d := store.DeliveryRecord{
		Delivery:       api.Delivery{ID: "dlv_1", EventID: "e1", EventType: "t", CreatedAt: now, NextAttemptAt: &now},
		SubscriptionID: "sub_1", Body: []byte("{}"), WindowFrom: now,
	}
	if added, err := st.AddDelivery(ctx, d); err != nil || !added {
		t.Fatalf("add %v %v", added, err)
	}
	if ok, err := st.Claim(ctx, d, now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	if ok, err := st.Claim(ctx, d, now.Add(time.Minute)); err != nil || ok {
		t.Fatalf("claimed twice %v %v", ok, err)
	}
	if _, err := db.Exec(ctx, "UPDATE event_subscriptions SET event_types = 'nope'"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Subscriptions(ctx, false); err == nil {
		t.Fatal("bad event types read")
	}
	_ = db.Close()
	r.ID = "sub_1"
	for name, err := range map[string]error{
		"create":    st.CreateSubscription(ctx, r),
		"save":      st.SaveSubscription(ctx, r, 1),
		"delete":    st.DeleteSubscription(ctx, "sub_1"),
		"failing":   st.SetFailing(ctx, "sub_1", nil),
		"redeliver": st.Redeliver(ctx, "sub_1", "dlv_1", now),
		"attempted": st.Attempted(ctx, "dlv_1", 1, api.Attempt{}, api.DeliverySucceeded, nil),
	} {
		if err == nil {
			t.Errorf("%s on a closed database", name)
		}
	}
	if _, err := st.Subscriptions(ctx, true); err == nil {
		t.Error("subscriptions")
	}
	if _, err := st.AddDelivery(ctx, d); err == nil {
		t.Error("add delivery")
	}
	if _, err := st.Claim(ctx, d, now); err == nil {
		t.Error("claim")
	}
	if _, err := st.Due(ctx, now, 1); err == nil {
		t.Error("due")
	}
	if _, err := st.Deliveries(ctx, "sub_1"); err == nil {
		t.Error("deliveries")
	}
}
