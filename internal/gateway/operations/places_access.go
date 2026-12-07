package operations

import (
	"context"
	"net/http"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
	wp "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

var errHere = &httpkit.Error{
	Status: http.StatusForbidden, Slug: "forbidden", Detail: "You don't have permission to change that place.",
}

// can refuses unless the principal may do c to object. The route let
// anyone through who may do c somewhere; this is the check on the place.
func (s *Server) can(ctx context.Context, c idapi.Capability, object string) error {
	if s.Authorizer == nil {
		return nil
	}
	ch, err := s.Authorizer.For(ctx)
	if err != nil {
		return identityFailure(err)
	}
	if !ch.Check(c, object, nil).Allowed {
		return errHere
	}
	return nil
}

// ParentTuples are the places as parent relationships: each site in the
// organisation, building in its site, floor in its building, and plan on its
// floor. Capabilities held on a place reach everything beneath it along
// these.
func ParentTuples(p wp.Places) []idapi.Tuple {
	parent := func(child, of string) idapi.Tuple {
		return idapi.Tuple{Object: child, Relation: idapi.RelParent, Subject: of}
	}
	out := []idapi.Tuple{}
	for _, site := range p.Sites {
		out = append(out, parent(idapi.TypeSite+":"+site.ID, idapi.OrganisationObject))
	}
	for _, b := range p.Buildings {
		out = append(out, parent(idapi.TypeBuilding+":"+b.ID, idapi.TypeSite+":"+b.SiteID))
	}
	for _, f := range p.Floors {
		out = append(out, parent(idapi.TypeFloor+":"+f.ID, idapi.TypeBuilding+":"+f.BuildingID))
		for _, plan := range f.Plans {
			out = append(out, parent(idapi.TypePlan+":"+plan.ID, idapi.TypeFloor+":"+f.ID))
		}
	}
	return out
}

// syncParents tells the authorizer where the places now are.
func (s *Server) syncParents(ctx context.Context) error {
	if s.Authorizer == nil {
		return nil
	}
	p, err := s.Workplace.Places(ctx)
	if err == nil {
		err = s.Authorizer.SyncParents(ctx, ParentTuples(p))
	}
	if err != nil {
		return placeFailure(err)
	}
	return nil
}

// forget drops a deleted place's relationships, so a new place can never
// inherit the grants of an old one, then re-reads the places.
func (s *Server) forget(ctx context.Context, object string) error {
	if s.Authorizer == nil {
		return nil
	}
	if err := s.Authorizer.Disown(ctx, object); err != nil {
		return placeFailure(err)
	}
	return s.syncParents(ctx)
}

// manageable is the places the principal may manage, with the sites and
// buildings above them kept so the tree still reads.
func (s *Server) manageable(ctx context.Context, p wp.Places) (wp.Places, error) {
	if s.Authorizer == nil {
		return p, nil
	}
	ch, err := s.Authorizer.For(ctx)
	if err != nil {
		return p, identityFailure(err)
	}
	return Visible(p, func(object string) bool { return ch.Check(idapi.PlacesManage, object, nil).Allowed }), nil
}

// Visible is the places can allows, with every site and building that holds
// an allowed place kept as the way to it.
func Visible(p wp.Places, can func(object string) bool) wp.Places {
	out := wp.Places{Organisation: p.Organisation, Sites: []wp.Site{}, Buildings: []wp.Building{}, Floors: []wp.Floor{}}
	floors := map[string]bool{}
	for _, f := range p.Floors {
		if can(idapi.TypeFloor + ":" + f.ID) {
			out.Floors = append(out.Floors, f)
			floors[f.BuildingID] = true
		}
	}
	buildings := map[string]bool{}
	for _, b := range p.Buildings {
		if floors[b.ID] || can(idapi.TypeBuilding+":"+b.ID) {
			out.Buildings = append(out.Buildings, b)
			buildings[b.SiteID] = true
		}
	}
	for _, site := range p.Sites {
		if buildings[site.ID] || can(idapi.TypeSite+":"+site.ID) {
			out.Sites = append(out.Sites, site)
		}
	}
	return out
}
