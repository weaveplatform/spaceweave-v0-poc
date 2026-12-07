package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	plans "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
	wp "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

var errNoPlans = errors.New("no floor plans are served here")

// Workplace is the places operators read and change.
type Workplace interface {
	wp.Service
	wp.Editor
}

// GetOperatorPlaces is every place, with every floor's plans.
func (s *Server) GetOperatorPlaces(
	ctx context.Context,
	_ operator.GetOperatorPlacesRequestObject,
) (operator.GetOperatorPlacesResponseObject, error) {
	if err := s.workplace(); err != nil {
		return nil, err
	}
	p, err := s.Workplace.Places(ctx)
	if err != nil {
		return nil, placeFailure(err)
	}
	if p, err = s.manageable(ctx, p); err != nil {
		return nil, err
	}
	out, err := as[operator.Places](p.Tree())
	return operator.GetOperatorPlaces200JSONResponse(out), err
}

// UpdateOrganisation renames the organisation or changes its region.
func (s *Server) UpdateOrganisation(
	ctx context.Context,
	req operator.UpdateOrganisationRequestObject,
) (operator.UpdateOrganisationResponseObject, error) {
	out, err := place[operator.Organisation](ctx, s, func(in wp.OrganisationInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, idapi.OrganisationObject); err != nil {
			return nil, err
		}
		v, err := s.Workplace.UpdateOrganisation(ctx, req.Params.BasedOn, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.UpdateOrganisation200JSONResponse(out), err
}

// CreateSite adds a site.
func (s *Server) CreateSite(
	ctx context.Context,
	_ operator.CreateSiteRequestObject,
) (operator.CreateSiteResponseObject, error) {
	out, err := place[operator.Site](ctx, s, func(in wp.SiteInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, idapi.OrganisationObject); err != nil {
			return nil, err
		}
		v, err := s.Workplace.CreateSite(ctx, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.CreateSite201JSONResponse(out), err
}

// UpdateSite changes a site.
func (s *Server) UpdateSite(
	ctx context.Context,
	req operator.UpdateSiteRequestObject,
) (operator.UpdateSiteResponseObject, error) {
	out, err := place[operator.Site](ctx, s, func(in wp.SiteInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, "site:"+req.SiteId); err != nil {
			return nil, err
		}
		v, err := s.Workplace.UpdateSite(ctx, req.SiteId, req.Params.BasedOn, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.UpdateSite200JSONResponse(out), err
}

// DeleteSite deletes a site with no buildings.
func (s *Server) DeleteSite(
	ctx context.Context,
	req operator.DeleteSiteRequestObject,
) (operator.DeleteSiteResponseObject, error) {
	return operator.DeleteSite204Response{}, s.remove(func() error {
		if err := s.can(ctx, idapi.PlacesManage, "site:"+req.SiteId); err != nil {
			return err
		}
		if err := s.Workplace.DeleteSite(ctx, req.SiteId, req.Params.BasedOn); err != nil {
			return err //nolint:wrapcheck // remove words it
		}
		return s.forget(ctx, "site:"+req.SiteId)
	})
}

// CreateBuilding adds a building to a site.
func (s *Server) CreateBuilding(
	ctx context.Context,
	req operator.CreateBuildingRequestObject,
) (operator.CreateBuildingResponseObject, error) {
	out, err := place[operator.Building](ctx, s, func(in wp.BuildingInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, "site:"+req.SiteId); err != nil {
			return nil, err
		}
		v, err := s.Workplace.CreateBuilding(ctx, req.SiteId, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.CreateBuilding201JSONResponse(out), err
}

// UpdateBuilding renames a building.
func (s *Server) UpdateBuilding(
	ctx context.Context,
	req operator.UpdateBuildingRequestObject,
) (operator.UpdateBuildingResponseObject, error) {
	out, err := place[operator.Building](ctx, s, func(in wp.BuildingInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, "building:"+req.BuildingId); err != nil {
			return nil, err
		}
		v, err := s.Workplace.UpdateBuilding(ctx, req.BuildingId, req.Params.BasedOn, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.UpdateBuilding200JSONResponse(out), err
}

// DeleteBuilding deletes a building with no floors.
func (s *Server) DeleteBuilding(
	ctx context.Context,
	req operator.DeleteBuildingRequestObject,
) (operator.DeleteBuildingResponseObject, error) {
	return operator.DeleteBuilding204Response{}, s.remove(func() error {
		if err := s.can(ctx, idapi.PlacesManage, "building:"+req.BuildingId); err != nil {
			return err
		}
		if err := s.Workplace.DeleteBuilding(ctx, req.BuildingId, req.Params.BasedOn); err != nil {
			return err //nolint:wrapcheck // remove words it
		}
		return s.forget(ctx, "building:"+req.BuildingId)
	})
}

// CreateFloor adds a floor to a building.
func (s *Server) CreateFloor(
	ctx context.Context,
	req operator.CreateFloorRequestObject,
) (operator.CreateFloorResponseObject, error) {
	out, err := place[operator.Floor](ctx, s, func(in wp.FloorInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, "building:"+req.BuildingId); err != nil {
			return nil, err
		}
		v, err := s.Workplace.CreateFloor(ctx, req.BuildingId, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.CreateFloor201JSONResponse(out), err
}

// UpdateFloor renames or renumbers a floor.
func (s *Server) UpdateFloor(
	ctx context.Context,
	req operator.UpdateFloorRequestObject,
) (operator.UpdateFloorResponseObject, error) {
	out, err := place[operator.Floor](ctx, s, func(in wp.FloorInput) (any, error) {
		if err := s.can(ctx, idapi.PlacesManage, "floor:"+req.FloorId); err != nil {
			return nil, err
		}
		v, err := s.Workplace.UpdateFloor(ctx, req.FloorId, req.Params.BasedOn, in)
		if err == nil {
			err = s.syncParents(ctx)
		}
		return v, err
	})
	return operator.UpdateFloor200JSONResponse(out), err
}

// DeleteFloor deletes a floor with no plans.
func (s *Server) DeleteFloor(
	ctx context.Context,
	req operator.DeleteFloorRequestObject,
) (operator.DeleteFloorResponseObject, error) {
	return operator.DeleteFloor204Response{}, s.remove(func() error {
		if err := s.can(ctx, idapi.PlacesManage, "floor:"+req.FloorId); err != nil {
			return err
		}
		if err := s.Workplace.DeleteFloor(ctx, req.FloorId, req.Params.BasedOn); err != nil {
			return err //nolint:wrapcheck // remove words it
		}
		return s.forget(ctx, "floor:"+req.FloorId)
	})
}

// AssignFloorPlan puts a floor plan on a floor and may make it current.
// Plans belong to the Floorplans module, so whether one exists and is
// approved is checked here, before the workplace records it.
func (s *Server) AssignFloorPlan(
	ctx context.Context,
	req operator.AssignFloorPlanRequestObject,
) (operator.AssignFloorPlanResponseObject, error) {
	if err := s.workplace(); err != nil {
		return nil, err
	}
	current := req.Params.Current != nil && *req.Params.Current
	if err := s.can(ctx, idapi.PlacesManage, "floor:"+req.FloorId); err != nil {
		return nil, err
	}
	if err := s.assignable(req.PlanId, current); err != nil {
		return nil, err
	}
	f, err := s.Workplace.AssignPlan(ctx, req.FloorId, req.Params.BasedOn, req.PlanId, current)
	if err != nil {
		return nil, placeFailure(err)
	}
	if err := s.syncParents(ctx); err != nil {
		return nil, err
	}
	out, err := as[operator.Floor](f)
	return operator.AssignFloorPlan200JSONResponse(out), err
}

// UnassignFloorPlan takes a floor plan off a floor.
func (s *Server) UnassignFloorPlan(
	ctx context.Context,
	req operator.UnassignFloorPlanRequestObject,
) (operator.UnassignFloorPlanResponseObject, error) {
	if err := s.workplace(); err != nil {
		return nil, err
	}
	if err := s.can(ctx, idapi.PlacesManage, "floor:"+req.FloorId); err != nil {
		return nil, err
	}
	f, err := s.Workplace.UnassignPlan(ctx, req.FloorId, req.Params.BasedOn, req.PlanId)
	if err != nil {
		return nil, placeFailure(err)
	}
	if err := s.syncParents(ctx); err != nil {
		return nil, err
	}
	out, err := as[operator.Floor](f)
	return operator.UnassignFloorPlan200JSONResponse(out), err
}

// assignable checks the plan exists and, to be current, is approved: a
// floor shows people its current plan, so it must be one a reviewer passed.
func (s *Server) assignable(id string, current bool) error {
	var entries []plans.Entry
	err := errNoPlans
	if s.Plans != nil {
		entries, err = s.Plans.List()
	}
	if err != nil {
		return &httpkit.Error{
			Status: http.StatusServiceUnavailable, Slug: "temporarily-unavailable",
			Detail: "The floor plans are temporarily unavailable.",
		}
	}
	for _, e := range entries {
		if e.ID != id {
			continue
		}
		if current && e.Status != plans.Approved {
			return &httpkit.Error{
				Status: http.StatusConflict, Slug: "state-conflict",
				Detail: fmt.Sprintf("Only an approved floor plan can be current; this one is %s.", e.Status),
			}
		}
		return nil
	}
	return &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "There is no such floor plan."}
}

// place decodes the body strictly into In and runs fn with it.
func place[Out, In any](ctx context.Context, s *Server, fn func(In) (any, error)) (Out, error) {
	var zero Out
	if err := s.workplace(); err != nil {
		return zero, err
	}
	var in In
	if err := decodeStrict(ctx, &in); err != nil {
		return zero, err
	}
	v, err := fn(in)
	if err != nil {
		return zero, placeFailure(err)
	}
	return as[Out](v)
}

func (s *Server) remove(fn func() error) error {
	if err := s.workplace(); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return placeFailure(err)
	}
	return nil
}

func (s *Server) workplace() error {
	if s.Workplace == nil {
		return &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "Places are not served here."}
	}
	return nil
}

// as converts a workplace value into the contract's type of the same JSON.
func as[T any](v any) (T, error) {
	var out T
	data, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		return out, fmt.Errorf("encode places: %w", err)
	}
	return out, nil
}

// placeFailure says what went wrong in the operator's terms.
func placeFailure(err error) error {
	// A refusal already worded for the caller passes as it is.
	var said *httpkit.Error
	if errors.As(err, &said) {
		return said
	}
	return httpkit.Failure(err, httpkit.Words{ //nolint:wrapcheck // the public problem itself
		NotFound: "There is no such place.", Unavailable: "The places are temporarily unavailable.",
	})
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
