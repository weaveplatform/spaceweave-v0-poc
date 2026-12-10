package app

import (
	"context"
	"fmt"
	"sync"

	"github.com/weaveplatform/spaceweave/internal/dashboard"
	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

const (
	dashboardActive   dashapi.BucketID = "active"
	dashboardInvited  dashapi.BucketID = "invited"
	dashboardDisabled dashapi.BucketID = "disabled"
	dashboardGroups   dashapi.BucketID = "groups"
	dashboardPolicies dashapi.BucketID = "policies"
	dashboardRecent   dashapi.BucketID = "recent"
)

type dashboardDirectory struct{ source idapi.DashboardDirectory }

type dashboardDirectoryKey struct{}

type directoryRequest map[kernel.ResourceType]func() (idapi.DashboardEntries, error)

func (d dashboardDirectory) bind(ctx context.Context) context.Context {
	read := directoryRequest{}
	for _, kind := range []kernel.ResourceType{kernel.ResUser, kernel.ResGroup, kernel.ResPolicy} {
		read[kind] = sync.OnceValues(func() (idapi.DashboardEntries, error) {
			return d.source.DashboardEntries(ctx, kind)
		})
	}
	return context.WithValue(ctx, dashboardDirectoryKey{}, read)
}

func (d dashboardDirectory) entries(ctx context.Context, kind kernel.ResourceType) (idapi.DashboardEntries, error) {
	if read, ok := ctx.Value(dashboardDirectoryKey{}).(directoryRequest); ok {
		return read[kind]()
	}
	return d.source.DashboardEntries(ctx, kind) //nolint:wrapcheck // the bucket adds directory context
}

func (d dashboardDirectory) card() dashapi.CardSource {
	return dashapi.CardSource{
		ID: dashapi.PeopleAccess, OrganisationWide: true, Buckets: []dashapi.BucketSource{
			d.bucket(dashboardActive, kernel.ResUser, idapi.StatusActive),
			d.bucket(dashboardInvited, kernel.ResUser, idapi.StatusInvited),
			d.bucket(dashboardDisabled, kernel.ResUser, idapi.StatusDisabled),
			d.bucket(dashboardGroups, kernel.ResGroup, ""),
			d.bucket(dashboardPolicies, kernel.ResPolicy, ""),
		},
	}
}

func (d dashboardDirectory) bucket(id dashapi.BucketID, kind kernel.ResourceType, status idapi.Status) dashapi.BucketSource {
	return dashapi.BucketSource{ID: id, Open: func(ctx context.Context, _ dashapi.Scope) (dashapi.Opened, error) {
		entries, err := d.entries(ctx, kind)
		if err != nil {
			return dashapi.Opened{}, fmt.Errorf("read dashboard directory: %w", err)
		}
		if !entries.Eligible {
			return dashapi.Opened{}, nil
		}
		return dashapi.Opened{Query: func(_ context.Context, window dashapi.Window) (dashapi.Selection, error) {
			if entries.Unavailable != nil {
				return dashapi.Selection{}, entries.Unavailable
			}
			rows := make([]dashapi.Item, 0, len(entries.Rows))
			for _, entry := range entries.Rows {
				if status == "" || entry.Status == status {
					rows = append(rows, dashapi.Item{ID: entry.ID, Name: entry.Name, Kind: kind})
				}
			}
			return dashboard.ResourcePage(rows, window), nil
		}}, nil
	}}
}

func dashboardAuditCard(events evapi.DashboardAudit) dashapi.CardSource {
	return dashapi.CardSource{ID: dashapi.AuditActivity, OrganisationWide: true, Buckets: []dashapi.BucketSource{{
		ID: dashboardRecent, PreviewLimit: 5,
		Open: func(ctx context.Context, _ dashapi.Scope) (dashapi.Opened, error) {
			allowed, err := dashboardAny(ctx, kernel.EventLogSRN, kernel.ListEvents)
			if err != nil || !allowed {
				return dashapi.Opened{}, err
			}
			return dashapi.Opened{Query: func(ctx context.Context, w dashapi.Window) (dashapi.Selection, error) {
				page, err := events.DashboardActivity(ctx, evapi.DashboardQuery{BeforeID: w.After.ID, BeforeAt: w.After.At, Limit: w.Limit})
				if err != nil {
					return dashapi.Selection{}, fmt.Errorf("project dashboard audit activity: %w", err)
				}
				result := dashapi.Selection{Count: page.Count, More: page.More, Items: make([]dashapi.Item, 0, len(page.Activity))}
				for _, event := range page.Activity {
					result.Items = append(result.Items, dashapi.Item{ID: event.ID, At: event.At, Area: event.Area, Summary: event.Summary})
				}
				return result, nil
			}}, nil
		},
	}}}
}
