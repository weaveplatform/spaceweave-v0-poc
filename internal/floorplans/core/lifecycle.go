// Package core owns Floorplans lifecycle decisions independently of storage and transport.
package core

import (
	"fmt"
	"slices"
	"time"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
)

var transitions = map[api.Status][]api.Status{
	api.Queued:     {api.Converting, api.Tracing},
	api.Converting: {api.Tracing, api.Failed, api.Queued},
	api.Tracing:    {api.Draft, api.Failed, api.Queued},
	api.Draft:      {api.Approved, api.Queued},
	api.Approved:   {api.Queued},
	api.Failed:     {api.Queued},
}

var reviews = map[api.Action]struct {
	from []api.Status
	to   api.Status
}{
	api.Approve: {[]api.Status{api.Draft}, api.Approved},
	api.Reject:  {[]api.Status{api.Draft, api.Approved}, api.Queued},
	api.Retry:   {[]api.Status{api.Failed}, api.Queued},
	api.Retrace: {[]api.Status{api.Draft, api.Failed}, api.Queued},
}

// Transition updates lifecycle state after validating the current state.
// The caller must serialize the decision and persistence of the changed entry.
func Transition(e *api.Entry, to api.Status, now func() time.Time) error {
	if !slices.Contains(transitions[e.Status], to) {
		return fmt.Errorf("%w: %s is %s, can't become %s", api.ErrTransition, e.ID, e.Status, to)
	}
	e.Status = to
	e.UpdatedAt = now().UTC()
	e.Progress = nil
	if to == api.Queued {
		forgetEdits(e)
	}
	return nil
}

// forgetEdits drops a plan's layout edits when it goes back to be traced:
// a new trace replaces the model the edits were made to, and their ids.
func forgetEdits(e *api.Entry) { e.EditDraft, e.EditedAt = nil, nil }

// Edit records a layout edit within the caller's atomic update: a working
// copy when publish is false, otherwise the plan's new model, which
// approves a draft. Only a plan in review (draft or approved) can be edited,
// and only from the version the editor loaded.
func Edit(e *api.Entry, publish bool, basedOn time.Time, now func() time.Time) error {
	if e.Status != api.Draft && e.Status != api.Approved {
		return fmt.Errorf("%w: %s is %s; only a plan in review can be edited", api.ErrTransition, e.ID, e.Status)
	}
	if !e.UpdatedAt.Equal(basedOn) {
		return fmt.Errorf("%w: %s was updated at %s, the edit began at %s",
			api.ErrStale, e.ID, e.UpdatedAt.Format(time.RFC3339Nano), basedOn.Format(time.RFC3339Nano))
	}
	t := now().UTC()
	if !publish {
		e.EditDraft = &t
		return nil
	}
	e.EditDraft, e.EditedAt = nil, &t
	e.Status, e.UpdatedAt, e.Progress = api.Approved, t, nil
	return nil
}

// ValidateAction rejects an unknown action before any storage lookup is needed.
func ValidateAction(action api.Action) error {
	if _, ok := reviews[action]; !ok {
		return fmt.Errorf("%w: %q", api.ErrAction, action)
	}
	return nil
}

// Review applies a review decision within the caller's atomic update.
func Review(e *api.Entry, action api.Action, note string, now func() time.Time) error {
	if err := ValidateAction(action); err != nil {
		return err
	}
	r := reviews[action]
	if !slices.Contains(r.from, e.Status) {
		return fmt.Errorf("%w: %s is %s, can't %s it", api.ErrTransition, e.ID, e.Status, action)
	}
	e.Status = r.to
	e.UpdatedAt = now().UTC()
	e.Progress = nil
	if r.to == api.Queued {
		forgetEdits(e)
	}
	switch action {
	case api.Reject:
		e.Note = note
	case api.Retry:
		e.Error = ""
	case api.Retrace:
		e.Error, e.Note = "", ""
	case api.Approve:
	}
	return nil
}

// Requeue allows attachment edits only before processing or after a draft/failure.
func Requeue(e *api.Entry, now func() time.Time) error {
	if e.Status == api.Queued {
		return nil
	}
	if !slices.Contains(reviews[api.Retrace].from, e.Status) {
		return fmt.Errorf("%w: %s is %s; its files can change once it is a draft or has failed",
			api.ErrTransition, e.ID, e.Status)
	}
	e.Status = api.Queued
	e.UpdatedAt = now().UTC()
	e.Progress = nil
	e.Error, e.Note = "", ""
	forgetEdits(e)
	return nil
}

// Deletable reports whether a plan can be deleted: any plan the worker is
// not converting or tracing, whose files it would otherwise go on writing.
func Deletable(e *api.Entry) error {
	if e.Status == api.Converting || e.Status == api.Tracing {
		return fmt.Errorf("%w: %s is %s; it can be deleted once that finishes", api.ErrTransition, e.ID, e.Status)
	}
	return nil
}
