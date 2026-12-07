// Package api publishes the Workplace module's contracts: the places plans
// belong to. An organisation owns sites, a site has buildings, a building
// has floors, and a floor has floor plans: its revisions, one of them
// current.
package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// OrganisationID is the one organisation's id. Every site names its
// organisation, so more than one later needs no migration of the sites.
const OrganisationID = "default"

// Organisation owns the sites and the brand.
type Organisation struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Region  string     `json:"region,omitempty"`
	SRN     kernel.SRN `json:"srn,omitempty"`
	Version int        `json:"version"`
}

// OrganisationInput is what an operator sets on the organisation.
type OrganisationInput struct {
	Name   string `json:"name"`
	Region string `json:"region,omitempty"`
}

// Site is a venue: a campus or an address with buildings.
type Site struct {
	ID             string `json:"id"`
	OrganisationID string `json:"organisationId"`
	SiteInput
	SRN     kernel.SRN `json:"srn,omitempty"`
	Version int        `json:"version"`
}

// SiteInput is what an operator sets on a site. Timezone is an IANA name;
// latitude and longitude are set together or not at all.
type SiteInput struct {
	Name      string   `json:"name"`
	Address   string   `json:"address,omitempty"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	Timezone  string   `json:"timezone"`
}

// Building is one building on a site.
type Building struct {
	ID     string `json:"id"`
	SiteID string `json:"siteId"`
	BuildingInput
	SRN     kernel.SRN `json:"srn,omitempty"`
	Version int        `json:"version"`
}

// BuildingInput is what an operator sets on a building.
type BuildingInput struct {
	Name string `json:"name"`
}

// Floor is one level of a building. Ordinal orders the floors (0 is the
// ground floor, negative ones are below it).
type Floor struct {
	ID         string `json:"id"`
	BuildingID string `json:"buildingId"`
	FloorInput
	// Plans are the floor plans assigned to the floor, newest first: its
	// revisions. Current is the one people see; empty until one is chosen.
	Plans   []PlanRef  `json:"plans"`
	Current string     `json:"current,omitempty"`
	SRN     kernel.SRN `json:"srn,omitempty"`
	Version int        `json:"version"`
}

// FloorInput is what an operator sets on a floor.
type FloorInput struct {
	Name    string `json:"name"`
	Ordinal int    `json:"ordinal"`
}

// PlanRef is a floor plan assigned to a floor.
type PlanRef struct {
	ID         string    `json:"id"`
	AssignedAt time.Time `json:"assignedAt"`
}

// Places is everything, as stored: flat lists that refer to their parents.
type Places struct {
	Organisation Organisation `json:"organisation"`
	Sites        []Site       `json:"sites"`
	Buildings    []Building   `json:"buildings"`
	Floors       []Floor      `json:"floors"`
}

// Site finds a site.
func (p Places) Site(id string) (Site, bool) {
	return find(p.Sites, func(s Site) bool { return s.ID == id })
}

// Building finds a building.
func (p Places) Building(id string) (Building, bool) {
	return find(p.Buildings, func(b Building) bool { return b.ID == id })
}

// Floor finds a floor.
func (p Places) Floor(id string) (Floor, bool) {
	return find(p.Floors, func(f Floor) bool { return f.ID == id })
}

// FloorOf is the floor a plan is assigned to.
func (p Places) FloorOf(planID string) (Floor, bool) {
	return find(p.Floors, func(f Floor) bool {
		return slices.ContainsFunc(f.Plans, func(r PlanRef) bool { return r.ID == planID })
	})
}

// Kernel is the place tree SRNs are made from: each site under the
// organisation, each building under its site, each floor under its
// building, and the floor each plan is on.
func (p Places) Kernel() kernel.PlaceTree {
	t := kernel.PlaceTree{Parent: map[kernel.Place]kernel.Place{}, PlanFloor: map[string]string{}}
	for _, s := range p.Sites {
		t.Parent[kernel.Place{Kind: kernel.PlaceSite, ID: s.ID}] = kernel.Organisation
	}
	for _, b := range p.Buildings {
		t.Parent[kernel.Place{Kind: kernel.PlaceBuilding, ID: b.ID}] = kernel.Place{Kind: kernel.PlaceSite, ID: b.SiteID}
	}
	for _, f := range p.Floors {
		t.Parent[kernel.Place{Kind: kernel.PlaceFloor, ID: f.ID}] = kernel.Place{Kind: kernel.PlaceBuilding, ID: f.BuildingID}
		for _, r := range f.Plans {
			t.PlanFloor[r.ID] = f.ID
		}
	}
	return t
}

// Keep is the places keep says yes to, with the sites and buildings above
// them, so a list still leads down to a floor someone may see. The
// organisation stays, as the root everything hangs from.
func (p Places) Keep(keep func(kernel.Place) bool) Places {
	t := p.Kernel()
	shown := map[kernel.Place]bool{}
	mark := func(pl kernel.Place) {
		if keep(pl) {
			for _, a := range t.Chain(pl) {
				shown[a] = true
			}
		}
	}
	for _, x := range p.Sites {
		mark(kernel.Place{Kind: kernel.PlaceSite, ID: x.ID})
	}
	for _, x := range p.Buildings {
		mark(kernel.Place{Kind: kernel.PlaceBuilding, ID: x.ID})
	}
	for _, x := range p.Floors {
		mark(kernel.Place{Kind: kernel.PlaceFloor, ID: x.ID})
	}
	out := Places{Organisation: p.Organisation, Sites: []Site{}, Buildings: []Building{}, Floors: []Floor{}}
	for _, x := range p.Sites {
		if shown[kernel.Place{Kind: kernel.PlaceSite, ID: x.ID}] {
			out.Sites = append(out.Sites, x)
		}
	}
	for _, x := range p.Buildings {
		if shown[kernel.Place{Kind: kernel.PlaceBuilding, ID: x.ID}] {
			out.Buildings = append(out.Buildings, x)
		}
	}
	for _, x := range p.Floors {
		if shown[kernel.Place{Kind: kernel.PlaceFloor, ID: x.ID}] {
			out.Floors = append(out.Floors, x)
		}
	}
	return out
}

// WithSRNs is a copy of p with every place's SRN filled in.
func (p Places) WithSRNs() Places {
	t := p.Kernel()
	out := Places{
		Organisation: p.Organisation, Sites: slices.Clone(p.Sites), Buildings: slices.Clone(p.Buildings),
		Floors: slices.Clone(p.Floors),
	}
	out.Organisation.SRN = kernel.OrganisationSRN
	for i, x := range out.Sites {
		out.Sites[i].SRN = t.PlaceSRN(kernel.Place{Kind: kernel.PlaceSite, ID: x.ID})
	}
	for i, x := range out.Buildings {
		out.Buildings[i].SRN = t.PlaceSRN(kernel.Place{Kind: kernel.PlaceBuilding, ID: x.ID})
	}
	for i, x := range out.Floors {
		out.Floors[i].SRN = t.PlaceSRN(kernel.Place{Kind: kernel.PlaceFloor, ID: x.ID})
	}
	return out
}

var listActions = map[kernel.PlaceKind]kernel.Action{
	kernel.PlaceSite: kernel.ListSites, kernel.PlaceBuilding: kernel.ListBuildings, kernel.PlaceFloor: kernel.ListFloors,
}

// Visible is the places the request's principal may list, each decided on
// its own SRN, and those also says yes to, with the sites and buildings
// above them; every SRN filled in. With no authorizer in ctx, everything.
func (p Places) Visible(ctx context.Context, also func(kernel.Place) bool) (Places, error) {
	az, ok := kernel.AuthorizerFrom(ctx)
	if !ok {
		return p.WithSRNs(), nil
	}
	t := p.Kernel()
	var failed error
	out := p.Keep(func(pl kernel.Place) bool {
		if failed != nil {
			return false
		}
		d, err := az.Authorize(ctx, listActions[pl.Kind], t.PlaceSRN(pl))
		if err != nil {
			failed = err
			return false
		}
		return d.Allowed() || also != nil && also(pl)
	})
	if failed != nil {
		return Places{}, fmt.Errorf("authorize: %w", failed)
	}
	return out.WithSRNs(), nil
}

func find[T any](items []T, match func(T) bool) (T, bool) {
	if i := slices.IndexFunc(items, match); i >= 0 {
		return items[i], true
	}
	var zero T
	return zero, false
}

// Tree is Places nested, as the APIs send it: sites by name, their
// buildings by name, and floors by ordinal.
type Tree struct {
	Organisation Organisation `json:"organisation"`
	Sites        []SiteNode   `json:"sites"`
}

// SiteNode is a site with its buildings.
type SiteNode struct {
	Site
	Buildings []BuildingNode `json:"buildings"`
}

// BuildingNode is a building with its floors.
type BuildingNode struct {
	Building
	Floors []Floor `json:"floors"`
}

// Tree nests the places.
func (p Places) Tree() Tree {
	byName := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	t := Tree{Organisation: p.Organisation, Sites: []SiteNode{}}
	for _, s := range p.Sites {
		node := SiteNode{Site: s, Buildings: []BuildingNode{}}
		for _, b := range p.Buildings {
			if b.SiteID != s.ID {
				continue
			}
			floors := []Floor{}
			for _, f := range p.Floors {
				if f.BuildingID == b.ID {
					floors = append(floors, f)
				}
			}
			slices.SortFunc(floors, func(x, y Floor) int { return x.Ordinal - y.Ordinal })
			node.Buildings = append(node.Buildings, BuildingNode{Building: b, Floors: floors})
		}
		slices.SortFunc(node.Buildings, func(x, y BuildingNode) int { return byName(x.Name, y.Name) })
		t.Sites = append(t.Sites, node)
	}
	slices.SortFunc(t.Sites, func(x, y SiteNode) int { return byName(x.Name, y.Name) })
	return t
}

// Service reads the places.
type Service interface {
	Places(ctx context.Context) (Places, error)
}

// Editor changes the places. Every change to an existing record names the
// version it was read at and fails with ErrStale if it has moved on.
// Deletes refuse a record that still has children (ErrInUse) rather than
// removing them too.
type Editor interface {
	UpdateOrganisation(ctx context.Context, basedOn int, in OrganisationInput) (Organisation, error)

	CreateSite(ctx context.Context, in SiteInput) (Site, error)
	UpdateSite(ctx context.Context, id string, basedOn int, in SiteInput) (Site, error)
	DeleteSite(ctx context.Context, id string, basedOn int) error

	CreateBuilding(ctx context.Context, siteID string, in BuildingInput) (Building, error)
	UpdateBuilding(ctx context.Context, id string, basedOn int, in BuildingInput) (Building, error)
	DeleteBuilding(ctx context.Context, id string, basedOn int) error

	CreateFloor(ctx context.Context, buildingID string, in FloorInput) (Floor, error)
	UpdateFloor(ctx context.Context, id string, basedOn int, in FloorInput) (Floor, error)
	DeleteFloor(ctx context.Context, id string, basedOn int) error

	// AssignPlan puts a plan on a floor (if it isn't already) and, with
	// current, makes it the one people see. A plan on another floor is
	// refused with ErrAssigned. Whether the plan exists and may be current
	// is the caller's to check: plans belong to the Floorplans module.
	AssignPlan(ctx context.Context, floorID string, basedOn int, planID string, current bool) (Floor, error)
	// UnassignPlan takes a plan off a floor; the plan itself stays.
	UnassignPlan(ctx context.Context, floorID string, basedOn int, planID string) (Floor, error)
}

// Errors.
var (
	ErrNotFound = kernel.Mark(kernel.ErrNotFound, "workplace: not found")
	ErrStale    = kernel.Mark(kernel.ErrStale, "workplace: changed since it was read")
	ErrInUse    = kernel.Mark(kernel.ErrConflict, "workplace: in use")
	ErrAssigned = kernel.Mark(kernel.ErrConflict, "workplace: plan is on another floor")
	ErrInvalid  = kernel.Mark(kernel.ErrInvalid, "workplace: invalid")
)

// ConflictError says why a change was refused, in words a form can show.
// Its Kind is ErrInUse or ErrAssigned.
type ConflictError = kernel.Conflict

// InvalidError lists every problem with an input, so a form can show them
// all at once. Its Kind is ErrInvalid.
type InvalidError = kernel.Invalid
