package server

import (
	"context"
	"net/http"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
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
	if entries, err = p.server.visible(ctx, entries); err != nil {
		return p.refusal(err), nil
	}
	// A plan the person may not see is as good as not approved here, so a
	// floor only someone else may see shows no plan.
	approved := map[string]bool{}
	for _, e := range entries {
		approved[e.ID] = e.Status == api.Approved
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
	if ch, err := p.server.checker(ctx); err != nil {
		return p.refusal(err), nil
	} else if ch != nil {
		places = seen(places, func(f wpapi.Floor) bool {
			return approved[f.Current] || ch.Check(idapi.PlansView, idapi.TypeFloor+":"+f.ID, nil).Allowed
		})
	}
	return productJSON(http.StatusOK, places.Tree()), nil
}

// seen is the floors the person may see, or whose plan they may see, and
// the sites and buildings on the way to them: someone with access to one
// floor sees that floor in its building and site, and nothing else.
func seen(places wpapi.Places, shown func(wpapi.Floor) bool) wpapi.Places {
	floors := []wpapi.Floor{}
	buildings := map[string]bool{}
	for _, f := range places.Floors {
		if shown(f) {
			floors = append(floors, f)
			buildings[f.BuildingID] = true
		}
	}
	sites := map[string]bool{}
	bs := []wpapi.Building{}
	for _, b := range places.Buildings {
		if buildings[b.ID] {
			bs = append(bs, b)
			sites[b.SiteID] = true
		}
	}
	ss := []wpapi.Site{}
	for _, s := range places.Sites {
		if sites[s.ID] {
			ss = append(ss, s)
		}
	}
	places.Floors, places.Buildings, places.Sites = floors, bs, ss
	return places
}
