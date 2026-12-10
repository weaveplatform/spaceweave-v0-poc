package events

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
)

func (m *Module) DashboardActivity(ctx context.Context, q api.DashboardQuery) (api.DashboardPage, error) {
	// The owning module also checks the action so another caller of the
	// published in-process interface cannot accidentally bypass it.
	if err := kernel.Check(ctx, kernel.ListEvents, kernel.EventLogSRN); err != nil {
		return api.DashboardPage{}, fmt.Errorf("dashboard audit permission: %w", err)
	}
	events, count, more, err := m.outbox.DashboardAudit(ctx, outbox.AuditPosition{At: q.BeforeAt, ID: q.BeforeID}, min(max(q.Limit, 0), 100))
	if err != nil {
		return api.DashboardPage{}, fmt.Errorf("read dashboard audit: %w", err)
	}
	page := api.DashboardPage{Count: count, More: more, Activity: make([]api.DashboardActivity, 0, len(events))}
	for _, event := range events {
		// Catalogue descriptions are static. Rendered messages may interpolate
		// subjects, user values, actor names or event data.
		area, summary := "other", "Audit event recorded"
		if known, ok := m.cat.Lookup(event.Type); ok && known.Description != "" {
			area, summary = known.Area, known.Description
		}
		page.Activity = append(page.Activity, api.DashboardActivity{ID: event.ID, At: event.Time, Area: area, Summary: summary})
	}
	return page, nil
}
