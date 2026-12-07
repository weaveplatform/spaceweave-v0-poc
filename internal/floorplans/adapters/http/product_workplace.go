package server

import (
	"context"
	"net/http"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// GetPlaces is where the plans are, as people browsing them see it: each
// floor shows its current plan only while that plan is approved, and none
// of its history. A plan sent back for another trace drops out until it is
// approved again, rather than showing people a draft.
func (p productServer) GetPlaces(
	ctx context.Context,
	_ transport.GetPlacesRequestObject,
) (transport.GetPlacesResponseObject, error) {
	if p.server.Workplace == nil {
		return productProblem(http.StatusNotFound, "Places are not served here."), nil
	}
	places, err := p.server.Workplace.Places(ctx)
	if err != nil {
		p.server.log().Error("places unavailable", "err", err)
		return productProblem(http.StatusServiceUnavailable, "The places are temporarily unavailable."), nil
	}
	entries, err := p.server.Store.List()
	if err != nil {
		return p.failure(err), nil
	}
	approved := map[string]bool{}
	for _, e := range entries {
		approved[e.ID] = e.Status == api.Approved
	}
	tree := places.Kernel()
	seen := map[string]bool{}
	az, deciding := kernel.AuthorizerFrom(ctx)
	if places, err = places.Visible(ctx, func(pl kernel.Place) bool {
		f, ok := places.Floor(pl.ID)
		if pl.Kind != kernel.PlaceFloor || !ok || !approved[f.Current] || !deciding {
			return false
		}
		d, err := az.Authorize(ctx, kernel.GetFloorPlan, tree.PlanSRN(f.Current))
		seen[f.Current] = err == nil && d.Allowed()
		return seen[f.Current]
	}); err != nil {
		p.server.log().Error("places unavailable", "err", err)
		return productProblem(http.StatusServiceUnavailable, "The places are temporarily unavailable."), nil
	}
	for i, f := range places.Floors {
		f.Plans = []wpapi.PlanRef{}
		if !approved[f.Current] {
			f.Current = ""
		}
		for _, r := range places.Floors[i].Plans {
			if r.ID == f.Current {
				f.Plans = append(f.Plans, r)
			}
		}
		places.Floors[i] = f
	}
	return productJSON(http.StatusOK, places.Tree()), nil
}
