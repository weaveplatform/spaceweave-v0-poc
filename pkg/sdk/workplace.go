package sdk

import (
	"context"
	"net/http"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// GetPlaces is the organisation's sites, buildings and floors as people
// browsing plans see them: each floor's current plan, while it is approved.
func (c *Client) GetPlaces(ctx context.Context) (*api.Places, error) {
	return decoded[api.Places](c.API.GetPlaces(ctx))
}

// OperatorPlaces is every place with every floor's plans. Each record's
// Version is the basedOn a change to it names.
func (c *Client) OperatorPlaces(ctx context.Context) (*operator.Places, error) {
	return decoded[operator.Places](c.Operator.GetOperatorPlaces(ctx))
}

// UpdateOrganisation renames the organisation or changes its region.
func (c *Client) UpdateOrganisation(ctx context.Context, basedOn int, in operator.OrganisationInput) (*operator.Organisation, error) {
	return decoded[operator.Organisation](c.Operator.UpdateOrganisation(ctx, &operator.UpdateOrganisationParams{BasedOn: basedOn}, in))
}

// CreateSite adds a site.
func (c *Client) CreateSite(ctx context.Context, in operator.SiteInput) (*operator.Site, error) {
	return decoded[operator.Site](c.Operator.CreateSite(ctx, in))
}

// UpdateSite changes a site.
func (c *Client) UpdateSite(ctx context.Context, id string, basedOn int, in operator.SiteInput) (*operator.Site, error) {
	return decoded[operator.Site](c.Operator.UpdateSite(ctx, id, &operator.UpdateSiteParams{BasedOn: basedOn}, in))
}

// DeleteSite deletes a site with no buildings.
func (c *Client) DeleteSite(ctx context.Context, id string, basedOn int) error {
	return closed(checked(c.Operator.DeleteSite(ctx, id, &operator.DeleteSiteParams{BasedOn: basedOn})))
}

// CreateBuilding adds a building to a site.
func (c *Client) CreateBuilding(ctx context.Context, siteID string, in operator.BuildingInput) (*operator.Building, error) {
	return decoded[operator.Building](c.Operator.CreateBuilding(ctx, siteID, in))
}

// UpdateBuilding renames a building.
func (c *Client) UpdateBuilding(ctx context.Context, id string, basedOn int, in operator.BuildingInput) (*operator.Building, error) {
	return decoded[operator.Building](c.Operator.UpdateBuilding(ctx, id, &operator.UpdateBuildingParams{BasedOn: basedOn}, in))
}

// DeleteBuilding deletes a building with no floors.
func (c *Client) DeleteBuilding(ctx context.Context, id string, basedOn int) error {
	return closed(checked(c.Operator.DeleteBuilding(ctx, id, &operator.DeleteBuildingParams{BasedOn: basedOn})))
}

// CreateFloor adds a floor to a building.
func (c *Client) CreateFloor(ctx context.Context, buildingID string, in operator.FloorInput) (*operator.Floor, error) {
	return decoded[operator.Floor](c.Operator.CreateFloor(ctx, buildingID, in))
}

// UpdateFloor renames or renumbers a floor.
func (c *Client) UpdateFloor(ctx context.Context, id string, basedOn int, in operator.FloorInput) (*operator.Floor, error) {
	return decoded[operator.Floor](c.Operator.UpdateFloor(ctx, id, &operator.UpdateFloorParams{BasedOn: basedOn}, in))
}

// DeleteFloor deletes a floor with no plans.
func (c *Client) DeleteFloor(ctx context.Context, id string, basedOn int) error {
	return closed(checked(c.Operator.DeleteFloor(ctx, id, &operator.DeleteFloorParams{BasedOn: basedOn})))
}

// AssignFloorPlan puts a floor plan on a floor and, with current, makes it
// the plan people see (it must be approved).
func (c *Client) AssignFloorPlan(ctx context.Context, floorID string, basedOn int, planID string, current bool) (*operator.Floor, error) {
	return decoded[operator.Floor](c.Operator.AssignFloorPlan(ctx, floorID, planID,
		&operator.AssignFloorPlanParams{BasedOn: basedOn, Current: &current}))
}

// UnassignFloorPlan takes a floor plan off a floor; the plan is kept.
func (c *Client) UnassignFloorPlan(ctx context.Context, floorID string, basedOn int, planID string) (*operator.Floor, error) {
	return decoded[operator.Floor](c.Operator.UnassignFloorPlan(ctx, floorID, planID,
		&operator.UnassignFloorPlanParams{BasedOn: basedOn}))
}

// closed finishes a reply with no body.
func closed(resp *http.Response, err error) error {
	if err != nil {
		return err
	}
	return resp.Body.Close() //nolint:wrapcheck // nothing was read; closing cannot lose data
}
