package api

import (
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// FileRef is a file of a plan's floor package, in an event.
type FileRef struct {
	Role   string `json:"role"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// PlanPrevious is what a plan's status was before an event.
type PlanPrevious struct {
	Status Status `json:"status,omitempty"`
}

// PlanEvent is a step in a plan's life. Status is the plan's status after
// it, with Previous the one before when it changed. Title is kept only
// where nothing else will say it: the uploaded file's name, a deleted
// plan's title.
type PlanEvent struct {
	Plan     string        `json:"plan"`
	Title    string        `json:"title,omitempty"`
	Status   Status        `json:"status,omitempty"`
	Attempt  int           `json:"attempt,omitempty"`
	Note     string        `json:"note,omitempty"`
	Error    string        `json:"error,omitempty"`
	File     *FileRef      `json:"file,omitempty"`
	Previous *PlanPrevious `json:"previous,omitempty"`
}

func plan(n kernel.Names, d PlanEvent) string { return n.Ref("plan", d.Plan) }

func actor(n kernel.Names, e kernel.Event) string { return n.Actor(e.Actor) }

func role(f *FileRef) string {
	if f != nil && f.Role == RoleSpaces {
		return "the space plan " + f.Name
	}
	if f != nil {
		return "the reference " + f.Name
	}
	return "a file"
}

// define is a floor plan event type.
func define(verb, description string, render func(n kernel.Names, e kernel.Event, d PlanEvent) string) kernel.EventDef[PlanEvent] {
	return kernel.DefineEvent("floorplans", "floor_plan", verb, 1, description, render)
}

// Floorplans' event types: a plan's whole life, from upload through
// tracing and review to deletion.
var (
	EventPlanUploaded = define("uploaded", "A drawing was uploaded as a new floor plan",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " uploaded " + d.Title + " as a new floor plan"
		})
	EventConversionStarted = define("conversion_started", "A floor plan's drawing started converting",
		func(n kernel.Names, _ kernel.Event, d PlanEvent) string {
			return "Spaceweave started converting the drawing of " + plan(n, d)
		})
	EventTracingStarted = define("tracing_started", "A floor plan started tracing",
		func(n kernel.Names, _ kernel.Event, d PlanEvent) string {
			return "Spaceweave started tracing " + plan(n, d)
		})
	EventPlanSubmitted = define("submitted", "A floor plan was traced and submitted for review",
		func(n kernel.Names, _ kernel.Event, d PlanEvent) string {
			return plan(n, d) + " was traced and is ready for review"
		})
	EventPlanFailed = define("failed", "A floor plan couldn't be converted or traced",
		func(n kernel.Names, _ kernel.Event, d PlanEvent) string {
			return plan(n, d) + " couldn't be traced: " + d.Error
		})
	EventPlanRequeued = define("requeued", "A floor plan went back in the queue to be traced again",
		func(n kernel.Names, _ kernel.Event, d PlanEvent) string {
			return plan(n, d) + " went back in the queue to be traced again"
		})
	EventPlanApproved = define("approved", "A floor plan was approved, so people see it",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " approved " + plan(n, d)
		})
	EventPlanRejected = define("rejected", "A floor plan was sent back for another trace",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			s := actor(n, e) + " sent " + plan(n, d) + " back"
			if d.Note != "" {
				s += ": " + d.Note
			}
			return s
		})
	EventPlanRetried = define("retried", "A failed floor plan was queued to try again",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " tried " + plan(n, d) + " again"
		})
	EventRetraceRequested = define("retrace_requested", "A floor plan was queued to be traced afresh",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " asked for " + plan(n, d) + " to be traced again"
		})
	EventFileAttached = define("file_attached", "A space plan or reference was added to a floor plan",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " added " + role(d.File) + " to " + plan(n, d)
		})
	EventFileDetached = define("file_detached", "A space plan or reference was removed from a floor plan",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " removed " + role(d.File) + " from " + plan(n, d)
		})
	EventPlanEdited = define("edited", "Layout changes to a floor plan were saved as a working copy",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " saved layout changes to " + plan(n, d)
		})
	EventEditDiscarded = define("edit_discarded", "Unpublished layout changes to a floor plan were discarded",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " discarded unpublished layout changes to " + plan(n, d)
		})
	EventPlanPublished = define("published", "Layout changes became a floor plan's layout, approving a draft",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			return actor(n, e) + " published layout changes to " + plan(n, d)
		})
	EventPlanDeleted = define("deleted", "A floor plan and its files were deleted",
		func(n kernel.Names, e kernel.Event, d PlanEvent) string {
			name := d.Title
			if name == "" {
				name = d.Plan
			}
			return actor(n, e) + " deleted the floor plan " + name
		})
)

// EventTypes are Floorplans' entries in the event catalogue.
func EventTypes() []kernel.EventType {
	defs := []kernel.EventDef[PlanEvent]{
		EventPlanUploaded, EventConversionStarted, EventTracingStarted, EventPlanSubmitted, EventPlanFailed,
		EventPlanRequeued, EventPlanApproved, EventPlanRejected, EventPlanRetried, EventRetraceRequested,
		EventFileAttached, EventFileDetached, EventPlanEdited, EventEditDiscarded, EventPlanPublished, EventPlanDeleted,
	}
	out := make([]kernel.EventType, len(defs))
	for i, d := range defs {
		out[i] = d.EventType
	}
	return out
}

// ReviewEvent is the event type of a reviewer's action.
func ReviewEvent(a Action) kernel.EventDef[PlanEvent] {
	switch a {
	case Approve:
		return EventPlanApproved
	case Reject:
		return EventPlanRejected
	case Retry:
		return EventPlanRetried
	case Retrace:
	}
	return EventRetraceRequested
}

// TransitionEvent is the event type of the worker moving a plan to
// status to.
func TransitionEvent(to Status) kernel.EventDef[PlanEvent] {
	switch to {
	case Converting:
		return EventConversionStarted
	case Tracing:
		return EventTracingStarted
	case Draft:
		return EventPlanSubmitted
	case Failed:
		return EventPlanFailed
	case Approved:
		return EventPlanApproved
	case Queued:
	}
	return EventPlanRequeued
}
