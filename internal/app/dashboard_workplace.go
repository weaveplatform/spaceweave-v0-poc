package app

import (
	"context"
	"fmt"
	"sync"

	"github.com/weaveplatform/spaceweave/internal/dashboard"
	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	planapi "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

const (
	dashboardSites          dashapi.BucketID = "sites"
	dashboardBuildings      dashapi.BucketID = "buildings"
	dashboardFloors         dashapi.BucketID = "floors"
	dashboardApproved       dashapi.BucketID = "approved"
	dashboardReview         dashapi.BucketID = "review"
	dashboardWorking        dashapi.BucketID = "working"
	dashboardFailed         dashapi.BucketID = "failed"
	dashboardOther          dashapi.BucketID = "other"
	dashboardPlanReview     dashapi.BucketID = "reviewPlans"
	dashboardPlanRetrace    dashapi.BucketID = "failedPlans"
	dashboardFloorAssign    dashapi.BucketID = "floorsWithoutCurrentPlan"
	dashboardPlanUnassigned dashapi.BucketID = "unassignedPlans"
)

var statusBuckets = []dashapi.BucketID{dashboardApproved, dashboardReview, dashboardWorking, dashboardFailed, dashboardOther}

type dashboardWorkplace struct {
	places wpapi.Service
	plans  dashboardPlansReader
}

type dashboardPlansReader interface {
	List() ([]planapi.Entry, error)
}

type dashboardWorkplaceKey struct{}

// Share the owning modules' reads and policy decisions across all the buckets in
// one request. Each subsequent page binds a fresh projection.
func (w dashboardWorkplace) bind(ctx context.Context) context.Context {
	read := sync.OnceValues(func() (dashboardWorkProjection, error) { return w.project(ctx) })
	return context.WithValue(ctx, dashboardWorkplaceKey{}, read)
}

func (w dashboardWorkplace) projection(ctx context.Context) (dashboardWorkProjection, error) {
	read, ok := ctx.Value(dashboardWorkplaceKey{}).(func() (dashboardWorkProjection, error))
	if ok {
		return read()
	}
	return w.project(ctx)
}

type dashboardWorkProjection struct {
	sites    []dashapi.Site
	buckets  map[dashapi.BucketID]*dashboardWorkBucket
	placeErr error
	planErr  error
}

type dashboardWorkBucket struct {
	items []dashapi.Item
	sites map[string]bool
	all   bool
}

func (p dashboardWorkProjection) bucket(id dashapi.BucketID) *dashboardWorkBucket {
	b := p.buckets[id]
	if b == nil {
		b = &dashboardWorkBucket{sites: map[string]bool{}}
		p.buckets[id] = b
	}
	return b
}

func (b *dashboardWorkBucket) add(item dashapi.Item) {
	b.allow(item.SiteID)
	b.items = append(b.items, item)
}

func (b *dashboardWorkBucket) allow(site string) {
	if site == "" {
		b.all = true
	} else {
		b.sites[site] = true
	}
}

func (w dashboardWorkplace) sites(ctx context.Context) ([]dashapi.Site, error) {
	projection, err := w.projection(ctx)
	if err == nil && projection.placeErr != nil {
		return nil, fmt.Errorf("%w: %w", dashapi.ErrUnavailable, projection.placeErr)
	}
	return projection.sites, err
}

func (w dashboardWorkplace) cards() []dashapi.CardSource {
	return []dashapi.CardSource{
		{ID: dashapi.NeedsAttention, Buckets: w.buckets(dashboardPlanReview, dashboardPlanRetrace, dashboardFloorAssign, dashboardPlanUnassigned)},
		{ID: dashapi.WorkplaceCoverage, Buckets: w.buckets(dashboardSites, dashboardBuildings, dashboardFloors)},
		{ID: dashapi.FloorPlanStatus, Buckets: w.buckets(statusBuckets...)},
	}
}

func (w dashboardWorkplace) buckets(ids ...dashapi.BucketID) []dashapi.BucketSource {
	buckets := make([]dashapi.BucketSource, 0, len(ids))
	for _, id := range ids {
		buckets = append(buckets, dashapi.BucketSource{ID: id, Open: func(ctx context.Context, scope dashapi.Scope) (dashapi.Opened, error) {
			projection, err := w.projection(ctx)
			if err != nil {
				return dashapi.Opened{}, err
			}
			b := projection.buckets[id]
			if b == nil || scope.SiteID == "" && !b.all && len(b.sites) == 0 || scope.SiteID != "" && !b.sites[scope.SiteID] {
				return dashapi.Opened{}, nil
			}
			return dashapi.Opened{Query: func(_ context.Context, window dashapi.Window) (dashapi.Selection, error) {
				if projection.placeErr != nil {
					return dashapi.Selection{}, projection.placeErr
				}
				if projection.planErr != nil && isPlanBucket(id) {
					return dashapi.Selection{}, projection.planErr
				}
				rows := make([]dashapi.Item, 0, len(b.items))
				for _, row := range b.items {
					if scope.SiteID == "" || row.SiteID == scope.SiteID {
						rows = append(rows, row)
					}
				}
				return dashboard.ResourcePage(rows, window), nil
			}}, nil
		}})
	}
	return buckets
}

func isPlanBucket(id dashapi.BucketID) bool {
	switch id {
	case dashboardSites, dashboardBuildings, dashboardFloors, dashboardFloorAssign:
		return false
	default:
		return true
	}
}

func (w dashboardWorkplace) project(ctx context.Context) (dashboardWorkProjection, error) {
	projection := dashboardWorkProjection{buckets: map[dashapi.BucketID]*dashboardWorkBucket{}}
	if err := projection.allowPlaceCollections(ctx); err != nil {
		return dashboardWorkProjection{}, err
	}
	places, err := w.places.Places(ctx)
	if err != nil {
		projection.placeErr = fmt.Errorf("load dashboard places: %w", err)
		if _, err := projection.allowInstallationPlans(ctx); err != nil {
			return dashboardWorkProjection{}, err
		}
		return projection, nil
	}
	tree := places.Kernel()
	for _, floor := range places.Floors {
		// Current is also an assignment, even if an older record lacks its revision reference.
		if floor.Current != "" && tree.PlanFloor[floor.Current] == "" {
			tree.PlanFloor[floor.Current] = floor.ID
		}
	}
	if err := projection.addPlaces(ctx, places.WithSRNs()); err != nil {
		return dashboardWorkProjection{}, err
	}
	if err := projection.addPlans(ctx, tree, w.plans); err != nil {
		return dashboardWorkProjection{}, err
	}
	for _, site := range places.Sites {
		// Places.Visible includes structural parents. Site choices require a
		// decision on the site itself as well as work inside its scope.
		srn := tree.PlaceSRN(kernel.Place{Kind: kernel.PlaceSite, ID: site.ID})
		allowed, err := dashboardAny(ctx, srn, kernel.ListSites)
		if err != nil {
			return dashboardWorkProjection{}, err
		}
		if allowed && projection.hasSiteWork(site.ID) {
			projection.sites = append(projection.sites, dashapi.Site{ID: site.ID, Name: site.Name})
		}
	}
	return projection, nil
}

func (p dashboardWorkProjection) allowPlaceCollections(ctx context.Context) error {
	for _, entry := range []struct {
		id         dashapi.BucketID
		srn        kernel.SRN
		read       kernel.Action
		management []kernel.Action
	}{
		{dashboardSites, "srn:spaceweave:places::site/*", kernel.GetSite, []kernel.Action{kernel.UpdateSite, kernel.DeleteSite, kernel.CreateBuilding}},
		{dashboardBuildings, "srn:spaceweave:places::site/*/building/*", kernel.GetBuilding, []kernel.Action{kernel.UpdateBuilding, kernel.DeleteBuilding, kernel.CreateFloor}},
		{dashboardFloors, "srn:spaceweave:places::site/*/building/*/floor/*", kernel.GetFloor, []kernel.Action{kernel.UpdateFloor, kernel.DeleteFloor, kernel.AssignFloorPlan, kernel.UnassignFloorPlan}},
		{dashboardFloorAssign, "srn:spaceweave:places::site/*/building/*/floor/*", kernel.GetFloor, []kernel.Action{kernel.AssignFloorPlan}},
	} {
		allowed, err := dashboardChecks(ctx, entry.srn, entry.read, entry.management...)
		if err != nil {
			return err
		}
		if allowed {
			p.bucket(entry.id).allow("")
		}
	}
	return nil
}

func (p dashboardWorkProjection) hasSiteWork(site string) bool {
	for _, bucket := range p.buckets {
		if bucket.sites[site] {
			return true
		}
	}
	return false
}

func dashboardAny(ctx context.Context, resource kernel.SRN, actions ...kernel.Action) (bool, error) {
	for _, action := range actions {
		ok, err := dashboard.Allowed(ctx, action, resource)
		if err != nil {
			return false, fmt.Errorf("decide dashboard responsibility: %w", err)
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func dashboardChecks(ctx context.Context, resource kernel.SRN, read kernel.Action, management ...kernel.Action) (bool, error) {
	allowed, err := dashboardAny(ctx, resource, read)
	if err != nil || !allowed {
		return false, err
	}
	return dashboardAny(ctx, resource, management...)
}

func (p dashboardWorkProjection) addPlaces(ctx context.Context, places wpapi.Places) error {
	for _, site := range places.Sites {
		ok, err := dashboardChecks(ctx, site.SRN, kernel.GetSite, kernel.UpdateSite, kernel.DeleteSite, kernel.CreateBuilding)
		if err != nil {
			return err
		}
		if ok {
			p.bucket(dashboardSites).add(dashapi.Item{ID: site.ID, Name: site.Name, Kind: kernel.ResSite, SiteID: site.ID})
		}
	}
	for _, building := range places.Buildings {
		ok, err := dashboardChecks(ctx, building.SRN, kernel.GetBuilding, kernel.UpdateBuilding, kernel.DeleteBuilding, kernel.CreateFloor)
		if err != nil {
			return err
		}
		if ok {
			p.bucket(dashboardBuildings).add(dashapi.Item{
				ID: building.ID, Name: building.Name, Kind: kernel.ResBuilding, SiteID: building.SiteID, BuildingID: building.ID,
			})
		}
	}
	for _, floor := range places.Floors {
		building, exists := places.Building(floor.BuildingID)
		if !exists {
			continue
		}
		item := dashapi.Item{
			ID: floor.ID, Name: floor.Name, Kind: kernel.ResFloor, SiteID: building.SiteID, BuildingID: building.ID, FloorID: floor.ID,
		}
		if err := p.addFloor(ctx, floor, item); err != nil {
			return err
		}
	}
	return nil
}

func (p dashboardWorkProjection) addFloor(ctx context.Context, floor wpapi.Floor, item dashapi.Item) error {
	assignment, err := dashboardChecks(ctx, floor.SRN, kernel.GetFloor, kernel.AssignFloorPlan)
	if err != nil {
		return err
	}
	if assignment {
		p.bucket(dashboardFloorAssign).allow(item.SiteID)
		if floor.Current == "" {
			p.bucket(dashboardFloorAssign).add(item)
		}
	}
	management, err := dashboardChecks(ctx, floor.SRN, kernel.GetFloor, kernel.UpdateFloor, kernel.DeleteFloor, kernel.UnassignFloorPlan)
	if management || assignment {
		p.bucket(dashboardFloors).add(item)
	}
	return err
}
