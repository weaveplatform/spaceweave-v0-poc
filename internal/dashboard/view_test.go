package dashboard

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type memoryView struct {
	version int
	layout  []byte
}

func (m *memoryView) DashboardView(context.Context) (int, []byte, error) {
	return m.version, m.layout, nil
}

func (m *memoryView) SaveDashboardView(_ context.Context, version int, layout []byte) (int, error) {
	if version != m.version {
		return 0, kernel.ErrStale
	}
	m.version++
	m.layout = slices.Clone(layout)
	return m.version, nil
}

func TestUnitDashboardViewDefaultsAndEligibility(t *testing.T) {
	az := &dashboardAuthorizer{allowed: map[kernel.SRN]bool{"attention": true, "people": true}}
	ctx := dashboardContext(t, "one", az)
	service := buildDashboard(t, []api.CardSource{
		{ID: api.PeopleAccess, OrganisationWide: true, Buckets: []api.BucketSource{openRows(active, "people", nil)}},
		{ID: api.NeedsAttention, Buckets: []api.BucketSource{openRows(review, "attention", nil)}},
		{ID: api.AuditActivity, OrganisationWide: true, Buckets: []api.BucketSource{openRows(active, "audit", nil)}},
	})
	st := &memoryView{}
	views := NewViews(service, st)
	v, err := views.View(ctx)
	if err != nil || v.Version != 0 || v.Columns != 2 || len(v.Cards) != 2 || v.Cards[0].CardID != api.NeedsAttention || st.layout != nil {
		t.Fatalf("default read: %+v, %v", v, err)
	}
	layout := api.Layout{Columns: 1, Cards: []api.Placement{
		{CardID: api.PeopleAccess, Column: 1, Visible: false},
		{CardID: api.NeedsAttention, Column: 1, Visible: true},
	}}
	v, err = views.UpdateView(ctx, 0, layout)
	if err != nil || v.Version != 1 || !slices.Equal(v.Cards, layout.Cards) {
		t.Fatalf("save layout: %+v, %v", v, err)
	}
	az.allowed["audit"] = true
	az.allowed["attention"] = false
	v, err = views.View(ctx)
	if err != nil || v.Version != 1 || v.Columns != 1 || !slices.Equal(v.Cards, []api.Placement{
		{CardID: api.PeopleAccess, Column: 1, Visible: false},
		{CardID: api.AuditActivity, Column: 1, Visible: true},
	}) {
		t.Fatalf("eligibility change: %+v, %v", v, err)
	}
	if _, err := views.UpdateView(ctx, 1, layout); !errors.Is(err, kernel.ErrInvalid) {
		t.Fatalf("ineligible card accepted: %v", err)
	}
	layout.Cards = []api.Placement{
		{CardID: api.AuditActivity, Column: 1},
		{CardID: api.AuditActivity, Column: 2},
	}
	if _, err := views.UpdateView(ctx, 1, layout); !errors.Is(err, kernel.ErrInvalid) {
		t.Fatalf("duplicate card or invalid column accepted: %v", err)
	}
	if _, err := views.ResetView(ctx, 0); !errors.Is(err, kernel.ErrStale) {
		t.Fatalf("stale reset accepted: %v", err)
	}
	v, err = views.ResetView(ctx, 1)
	if err != nil || v.Version != 2 || v.Columns != 2 || len(v.Cards) != 2 || !v.Cards[0].Visible || st.layout != nil {
		t.Fatalf("reset defaults: %+v, %v", v, err)
	}
}
