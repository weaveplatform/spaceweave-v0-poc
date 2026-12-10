package app

import (
	"context"
	"fmt"

	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	planapi "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var dashboardPlanManagement = []kernel.Action{
	kernel.UpdateFloorPlan, kernel.ApproveFloorPlan, kernel.RejectFloorPlan, kernel.RetraceFloorPlan, kernel.DeleteFloorPlan,
}

const installationPlans = kernel.SRN("srn:spaceweave:floorplans::*")

func (p dashboardWorkProjection) planEligibility(ctx context.Context, srn kernel.SRN, site string) (bool, error) {
	read, err := dashboardAny(ctx, srn, kernel.GetFloorPlan)
	if err != nil || !read {
		return false, err
	}
	managed, err := dashboardAny(ctx, srn, dashboardPlanManagement...)
	if err != nil || !managed {
		return false, err
	}
	for _, status := range statusBuckets {
		p.bucket(status).allow(site)
	}
	approve, err := dashboardAny(ctx, srn, kernel.ApproveFloorPlan)
	if err != nil {
		return false, err
	}
	if approve {
		p.bucket(dashboardPlanReview).allow(site)
	}
	retrace, err := dashboardAny(ctx, srn, kernel.RetraceFloorPlan)
	if err != nil {
		return false, err
	}
	if retrace {
		p.bucket(dashboardPlanRetrace).allow(site)
	}
	return true, nil
}

func (p dashboardWorkProjection) allowInstallationPlans(ctx context.Context) (bool, error) {
	installation, err := p.planEligibility(ctx, installationPlans, "")
	if installation {
		p.bucket(dashboardPlanUnassigned).allow("")
	}
	return installation, err
}

func (p *dashboardWorkProjection) addPlans(ctx context.Context, tree kernel.PlaceTree, plans dashboardPlansReader) error {
	installation, err := p.allowInstallationPlans(ctx)
	if err != nil {
		return err
	}
	// Collection grants can establish eligibility even when a permitted floor
	// has no plans to count. Every actual row is authorised separately.
	for place := range tree.Parent {
		if place.Kind != kernel.PlaceFloor {
			continue
		}
		site := tree.Parent[tree.Parent[place]].ID
		tree.PlanFloor["*"] = place.ID
		if _, err := p.planEligibility(ctx, tree.PlanSRN("*"), site); err != nil {
			return err
		}
	}
	delete(tree.PlanFloor, "*")
	entries, err := plans.List()
	if err != nil {
		p.planErr = fmt.Errorf("read dashboard floor plans: %w", err)
		return nil
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		if err := p.addPlan(ctx, tree, entry, installation); err != nil {
			return err
		}
	}
	return nil
}

func (p dashboardWorkProjection) addPlan(ctx context.Context, tree kernel.PlaceTree, entry planapi.Entry, installation bool) error {
	floor, assigned := tree.PlanFloor[entry.ID]
	if !assigned && !installation {
		return nil
	}
	building := tree.Parent[kernel.Place{Kind: kernel.PlaceFloor, ID: floor}]
	site := tree.Parent[building]
	item := dashapi.Item{
		ID: entry.ID, Name: entry.Title, Kind: kernel.ResPlan,
		SiteID: site.ID, BuildingID: building.ID, FloorID: floor,
	}
	srn := tree.PlanSRN(entry.ID)
	managed, err := p.planEligibility(ctx, srn, item.SiteID)
	if err != nil || !managed {
		return err
	}
	p.bucket(dashboardPlanStatus(entry.Status)).add(item)
	if !assigned {
		p.bucket(dashboardPlanUnassigned).add(item)
	}
	return p.addPlanAttention(ctx, srn, entry.Status, item)
}

func (p dashboardWorkProjection) addPlanAttention(ctx context.Context, srn kernel.SRN, status planapi.Status, item dashapi.Item) error {
	var action kernel.Action
	var bucket dashapi.BucketID
	switch status {
	case planapi.Draft:
		action, bucket = kernel.ApproveFloorPlan, dashboardPlanReview
	case planapi.Failed:
		action, bucket = kernel.RetraceFloorPlan, dashboardPlanRetrace
	default:
		return nil
	}
	allowed, err := dashboardAny(ctx, srn, action)
	if allowed {
		p.bucket(bucket).add(item)
	}
	return err
}

func dashboardPlanStatus(status planapi.Status) dashapi.BucketID {
	switch status {
	case planapi.Approved:
		return dashboardApproved
	case planapi.Draft:
		return dashboardReview
	case planapi.Queued, planapi.Converting, planapi.Tracing:
		return dashboardWorking
	case planapi.Failed:
		return dashboardFailed
	default:
		return dashboardOther
	}
}
