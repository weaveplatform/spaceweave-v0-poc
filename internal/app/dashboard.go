package app

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/dashboard"
	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

type dashboardIdentity interface {
	idapi.DashboardDirectory
	idapi.DashboardViews
}

type adminDashboard struct {
	workplace dashboardWorkplace
	directory dashboardDirectory
	reads     *dashboard.Service
	views     *dashboard.ViewService
}

func NewAdminDashboard(
	places wpapi.Service,
	plans dashboardPlansReader,
	people dashboardIdentity,
	events evapi.DashboardAudit,
) (dashapi.Dashboard, error) {
	work := dashboardWorkplace{places: places, plans: plans}
	directory := dashboardDirectory{source: people}
	cards := append(work.cards(), directory.card(), dashboardAuditCard(events))
	reads, err := dashboard.New(work.sites, cards)
	if err != nil {
		return nil, fmt.Errorf("assemble admin dashboard: %w", err)
	}
	return &adminDashboard{workplace: work, directory: directory, reads: reads, views: dashboard.NewViews(reads, people)}, nil
}

func (d *adminDashboard) bind(ctx context.Context) context.Context {
	return d.directory.bind(d.workplace.bind(ctx))
}

func (d *adminDashboard) Snapshot(ctx context.Context, scope dashapi.Scope) (dashapi.Snapshot, error) {
	return d.reads.Snapshot(d.bind(ctx), scope) //nolint:wrapcheck // the dashboard owns the result
}

func (d *adminDashboard) Items(ctx context.Context, in dashapi.PageRequest) (dashapi.Page, error) {
	return d.reads.Items(d.bind(ctx), in) //nolint:wrapcheck // the dashboard owns the result
}

func (d *adminDashboard) View(ctx context.Context) (dashapi.View, error) {
	return d.views.View(d.bind(ctx)) //nolint:wrapcheck // the dashboard owns the result
}

func (d *adminDashboard) UpdateView(ctx context.Context, basedOn int, layout dashapi.Layout) (dashapi.View, error) {
	return d.views.UpdateView(d.bind(ctx), basedOn, layout) //nolint:wrapcheck // the dashboard owns the result
}

func (d *adminDashboard) ResetView(ctx context.Context, basedOn int) (dashapi.View, error) {
	return d.views.ResetView(d.bind(ctx), basedOn) //nolint:wrapcheck // the dashboard owns the result
}
