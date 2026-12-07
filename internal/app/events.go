package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events"
	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	evstore "github.com/weaveplatform/spaceweave/internal/events/store"
	fpapi "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// Catalogue is every module's event types; an error is two modules
// claiming one type, or a badly named one.
func Catalogue() (*kernel.EventCatalogue, error) {
	return kernel.NewEventCatalogue( //nolint:wrapcheck // names the type at fault
		idapi.EventTypes(), wpapi.EventTypes(), fpapi.EventTypes(), evapi.EventTypes())
}

// errSplitOutbox is the outbox opened on another database than a module
// that publishes in its own transactions.
var errSplitOutbox = errors.New("events: the outbox, identity and event subscriptions must share a database")

// Events is the outbox every module publishes to, the relay that hands
// each event to its readers, and the Events module, which is one of them.
type Events struct {
	Outbox    *outbox.Store
	Publisher *outbox.Publisher
	Relay     *outbox.Relay
	Module    *events.Module
}

// OpenEvents is the outbox and the Events module over their database in
// dbs, which must be identity's; directories name what events refer to.
func OpenEvents(dbs *Databases, log *slog.Logger, directories ...evapi.Directory) (*Events, error) {
	db := dbs.For("outbox")
	if db == nil || dbs.For("events") != db {
		return nil, errSplitOutbox
	}
	if id := dbs.For("identity"); id != nil && id != db {
		return nil, errSplitOutbox
	}
	cat, err := Catalogue()
	if err != nil {
		return nil, fmt.Errorf("events: %w", err)
	}
	e := &Events{Outbox: outbox.NewStore(db)}
	// The relay is made after the publisher, which wakes it; the closure
	// reads it once both exist.
	e.Publisher = outbox.NewPublisher(e.Outbox, time.Now, rand.Reader, func() {
		if e.Relay != nil {
			e.Relay.Wake()
		}
	})
	m, err := events.New(events.Deps{
		Store: evstore.New(db), Outbox: e.Outbox, Publisher: e.Publisher, Catalogue: cat,
		Directories: directories, Log: log,
	})
	if err != nil {
		return nil, fmt.Errorf("events: %w", err)
	}
	e.Module = m
	e.Relay = outbox.NewRelay(e.Outbox, 5*time.Second, time.Now, log, m.Handler(), logged(log))
	return e, nil
}

// logged is a reader that logs each event, so a server's log tells what
// happened alongside what it did.
func logged(log *slog.Logger) outbox.Handler {
	return outbox.Handler{Name: "log", Handle: func(_ context.Context, e kernel.Event) error {
		log.Debug("event", "type", e.Type, "subject", e.Subject, "actor", e.Actor, "id", e.ID, "request", e.RequestID)
		return nil
	}}
}

// Run relays events and makes deliveries until ctx ends.
func (e *Events) Run(ctx context.Context) {
	go e.Module.Run(ctx, 5*time.Second)
	e.Relay.Run(ctx)
}

// PlaceNames are what each place is called now, keyed kind/id.
func PlaceNames(places wpapi.Service) evapi.Directory {
	return func(ctx context.Context) (map[string]string, error) {
		p, err := places.Places(ctx)
		if err != nil {
			return nil, fmt.Errorf("places: %w", err)
		}
		out := map[string]string{
			"organisation/" + p.Organisation.ID: p.Organisation.Name,
			"organisation/default":              p.Organisation.Name,
		}
		for _, s := range p.Sites {
			out["site/"+s.ID] = s.Name
		}
		for _, b := range p.Buildings {
			out["building/"+b.ID] = b.Name
		}
		for _, f := range p.Floors {
			out["floor/"+f.ID] = f.Name
		}
		return out, nil
	}
}

// PlanNames are each floor plan's title, keyed plan/id.
func PlanNames(plans fpapi.Service) evapi.Directory {
	return func(context.Context) (map[string]string, error) {
		es, err := plans.List()
		if err != nil {
			return nil, fmt.Errorf("floor plans: %w", err)
		}
		out := make(map[string]string, len(es))
		for _, e := range es {
			out["plan/"+e.ID] = e.Title
		}
		return out, nil
	}
}

// PlanLocator is a plan's SRN under its floor, from the places now.
func PlanLocator(places wpapi.Service) func(context.Context, string) kernel.SRN {
	tree := PlaceTree(places)
	return func(ctx context.Context, id string) kernel.SRN {
		t, err := tree(ctx)
		if err != nil {
			return kernel.PlaceTree{}.PlanSRN(id)
		}
		return t.PlanSRN(id)
	}
}
