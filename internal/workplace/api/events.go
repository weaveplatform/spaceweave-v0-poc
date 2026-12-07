package api

import (
	"strconv"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// The Workplace module's events. A deleted place keeps its name, as
// nothing is left to look it up from.

// OrganisationFields are what changes about the organisation.
type OrganisationFields struct {
	Name   *string `json:"name,omitempty"`
	Region *string `json:"region,omitempty"`
}

// OrganisationUpdated is the organisation renamed or moved region.
type OrganisationUpdated struct {
	OrganisationFields
	Previous OrganisationFields `json:"previous"`
}

// PlaceFields are what changes about a site, building or floor.
type PlaceFields struct {
	Name     *string `json:"name,omitempty"`
	Address  *string `json:"address,omitempty"`
	Timezone *string `json:"timezone,omitempty"`
	Ordinal  *int    `json:"ordinal,omitempty"`
}

// PlaceEvent is a site, building or floor created, changed or deleted.
// Parent is the site of a building or the building of a floor.
type PlaceEvent struct {
	Site     string `json:"site,omitempty"`
	Building string `json:"building,omitempty"`
	Floor    string `json:"floor,omitempty"`
	PlaceFields
	Previous *PlaceFields `json:"previous,omitempty"`
}

// PlanAssignment is a floor plan put on or taken off a floor.
type PlanAssignment struct {
	Floor   string `json:"floor"`
	Plan    string `json:"plan"`
	Current bool   `json:"current,omitempty"`
}

func place(n kernel.Names, kind, id string) string { return n.Ref(kind, id) }

func deleted(f PlaceFields, id string) string {
	if f.Name != nil {
		return *f.Name
	}
	return id
}

// Workplace's event types.
var (
	EventOrganisationUpdated = kernel.DefineEvent("places", "organisation", "updated", 1,
		"The organisation was renamed or its region changed",
		func(n kernel.Names, e kernel.Event, d OrganisationUpdated) string {
			if d.Previous.Name != nil {
				return n.Actor(e.Actor) + " renamed the organisation from " + *d.Previous.Name + " to " + *d.Name
			}
			return n.Actor(e.Actor) + " changed the organisation's region"
		})
	EventSiteCreated = kernel.DefineEvent("places", "site", "created", 1, "A site was created",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " created the site " + place(n, "site", d.Site)
		})
	EventSiteUpdated = kernel.DefineEvent("places", "site", "updated", 1, "A site was changed",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " changed the site " + place(n, "site", d.Site)
		})
	EventSiteDeleted = kernel.DefineEvent("places", "site", "deleted", 1, "A site was deleted",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " deleted the site " + deleted(d.PlaceFields, d.Site)
		})
	EventBuildingCreated = kernel.DefineEvent("places", "building", "created", 1, "A building was created",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " created the building " + place(n, "building", d.Building) + " at " + place(n, "site", d.Site)
		})
	EventBuildingUpdated = kernel.DefineEvent("places", "building", "updated", 1, "A building was renamed",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " renamed the building " + place(n, "building", d.Building)
		})
	EventBuildingDeleted = kernel.DefineEvent("places", "building", "deleted", 1, "A building was deleted",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " deleted the building " + deleted(d.PlaceFields, d.Building)
		})
	EventFloorCreated = kernel.DefineEvent("places", "floor", "created", 1, "A floor was created",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " created the floor " + place(n, "floor", d.Floor) + " in " + place(n, "building", d.Building)
		})
	EventFloorUpdated = kernel.DefineEvent("places", "floor", "updated", 1, "A floor was renamed or renumbered",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			s := n.Actor(e.Actor) + " changed the floor " + place(n, "floor", d.Floor)
			if d.Ordinal != nil {
				s += "; it is now level " + strconv.Itoa(*d.Ordinal)
			}
			return s
		})
	EventFloorDeleted = kernel.DefineEvent("places", "floor", "deleted", 1, "A floor was deleted",
		func(n kernel.Names, e kernel.Event, d PlaceEvent) string {
			return n.Actor(e.Actor) + " deleted the floor " + deleted(d.PlaceFields, d.Floor)
		})
	EventPlanAssigned = kernel.DefineEvent("places", "floor", "plan_assigned", 1,
		"A floor plan was put on a floor, or made the one people see",
		func(n kernel.Names, e kernel.Event, d PlanAssignment) string {
			s := n.Actor(e.Actor) + " put " + n.Ref("plan", d.Plan) + " on " + place(n, "floor", d.Floor)
			if d.Current {
				s += " as the plan people see"
			}
			return s
		})
	EventPlanUnassigned = kernel.DefineEvent("places", "floor", "plan_unassigned", 1,
		"A floor plan was taken off a floor",
		func(n kernel.Names, e kernel.Event, d PlanAssignment) string {
			return n.Actor(e.Actor) + " took " + n.Ref("plan", d.Plan) + " off " + place(n, "floor", d.Floor)
		})
)

// EventTypes are Workplace's entries in the event catalogue.
func EventTypes() []kernel.EventType {
	return []kernel.EventType{
		EventOrganisationUpdated.EventType,
		EventSiteCreated.EventType, EventSiteUpdated.EventType, EventSiteDeleted.EventType,
		EventBuildingCreated.EventType, EventBuildingUpdated.EventType, EventBuildingDeleted.EventType,
		EventFloorCreated.EventType, EventFloorUpdated.EventType, EventFloorDeleted.EventType,
		EventPlanAssigned.EventType, EventPlanUnassigned.EventType,
	}
}
