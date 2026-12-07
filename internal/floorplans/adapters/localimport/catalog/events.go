package catalog

import (
	"context"
	"log/slog"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Events records each change to a plan as an event, when set; Log hears
// of one that can't be.
//
// The catalogue is a file, not tables in the outbox's database, so there
// is no transaction to share: an event is published straight after
// catalog.json is replaced. If the process stops between the two, or the
// outbox can't be written, the change stands with no event. A fake
// transaction would hide that, not close it.
type Events struct {
	Publisher kernel.Publisher
	Log       *slog.Logger
	// Locate is a plan's SRN, under its floor when it is on one; without
	// it, every plan is named as on no floor.
	Locate func(ctx context.Context, plan string) kernel.SRN
}

// UseEvents makes the store publish its changes.
func (s *Store) UseEvents(e Events) { s.events = e }

func (s *Store) srn(ctx context.Context, id string) kernel.SRN {
	if s.events.Locate != nil {
		return s.events.Locate(ctx, id)
	}
	return kernel.PlaceTree{}.PlanSRN(id)
}

// publish records a change once it is saved; ctx says who made it, and is
// a background context for the worker, the inbox and the command line,
// which act as Spaceweave.
func (s *Store) publish(ctx context.Context, def kernel.EventDef[api.PlanEvent], d api.PlanEvent) {
	if s.events.Publisher == nil {
		return
	}
	if err := s.events.Publisher.Publish(ctx, def.Draft(s.srn(ctx, d.Plan), d)); err != nil && s.events.Log != nil {
		s.events.Log.Warn("a change to a floor plan was saved but not recorded as an event", "type", def.Type, "plan", d.Plan, "err", err)
	}
}

// planMoved is a plan's event data for a status change.
func planMoved(e Entry, was api.Status) api.PlanEvent {
	d := api.PlanEvent{Plan: e.ID, Status: e.Status, Attempt: e.Attempts}
	if was != "" && was != e.Status {
		d.Previous = &api.PlanPrevious{Status: was}
	}
	return d
}

// Bind is the store acting for ctx's principal, whose changes are
// recorded as theirs.
func (s *Store) Bind(ctx context.Context) api.Service { return bound{s: s, ctx: ctx} }

type bound struct {
	s   *Store
	ctx context.Context //nolint:containedctx // one request's view of the store
}

func (b bound) List() ([]Entry, error)               { return b.s.List() }
func (b bound) Get(id string) (Entry, error)         { return b.s.Get(id) }
func (b bound) PlanOf(path string) (Entry, error)    { return b.s.PlanOf(path) }
func (b bound) Delete(id string) error               { return b.s.delete(b.ctx, id) }
func (b bound) Detach(id, sha string) (Entry, error) { return b.s.detach(b.ctx, id, sha) }
func (b bound) Ingest(path string) (Entry, bool, error) {
	return b.s.ingest(b.ctx, path)
}

func (b bound) Review(id string, a Action, note string) (Status, Entry, error) {
	return b.s.review(b.ctx, id, a, note)
}

func (b bound) Attach(id, path, role string) (Entry, bool, error) {
	return b.s.attach(b.ctx, id, path, role)
}
