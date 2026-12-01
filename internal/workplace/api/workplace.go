// Package api publishes the Workplace module's contracts: the places plans
// belong to. An organisation owns sites, a site has buildings, a building
// has floors, and a floor has floor plans: its revisions, one of them
// current.
package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// OrganisationID is the one organisation's id. Every site names its
// organisation, so more than one later needs no migration of the sites.
const OrganisationID = "default"

// Organisation owns the sites and the brand.
type Organisation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Region  string `json:"region,omitempty"`
	Version int    `json:"version"`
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
	Version int `json:"version"`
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
	Version int `json:"version"`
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
	Plans   []PlanRef `json:"plans"`
	Current string    `json:"current,omitempty"`
	Version int       `json:"version"`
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
	ErrNotFound = errors.New("workplace: not found")
	ErrStale    = errors.New("workplace: changed since it was read")
	ErrInUse    = errors.New("workplace: in use")
	ErrAssigned = errors.New("workplace: plan is on another floor")
	ErrInvalid  = errors.New("workplace: invalid")
)

// ConflictError says why a change was refused, in words a form can show.
// It is ErrInUse or ErrAssigned to errors.Is.
type ConflictError struct {
	Kind   error
	Detail string
}

func (e *ConflictError) Error() string { return fmt.Sprintf("%v: %s", e.Kind, e.Detail) }

// Is matches the kind of conflict.
func (e *ConflictError) Is(target error) bool { return target == e.Kind }

// InvalidError lists every problem with an input, so a form can show them
// all at once.
type InvalidError struct{ Problems []string }

func (e *InvalidError) Error() string {
	return fmt.Sprintf("%v: %s", ErrInvalid, strings.Join(e.Problems, "; "))
}

// Is makes errors.Is(err, ErrInvalid) true.
func (e *InvalidError) Is(target error) bool { return target == ErrInvalid }
