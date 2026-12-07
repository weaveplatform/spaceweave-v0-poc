package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// recorder keeps what is published, or fails.
type recorder struct {
	drafts []kernel.Draft
	err    error
}

func (r *recorder) Publish(_ context.Context, ds ...kernel.Draft) error {
	if r.err != nil {
		return r.err
	}
	r.drafts = append(r.drafts, ds...)
	return nil
}

// named names ids from a map, else by the id.
type named map[string]string

func (n named) Ref(_, id string) string {
	if v, ok := n[id]; ok {
		return v
	}
	return id
}
func (named) SRN(s kernel.SRN) string { return string(s) }
func (named) Actor(string) string     { return "Sam" }

func TestUnitPlacesEvents(t *testing.T) {
	s := open(t)
	rec := &recorder{}
	s.UsePublisher(rec, slog.New(slog.DiscardHandler))
	m := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org := must[api.Organisation](t)(s.UpdateOrganisation(ctx, 1, api.OrganisationInput{Name: "Acme Ltd", Region: "eu"}))
	must[api.Organisation](t)(s.UpdateOrganisation(ctx, org.Version, api.OrganisationInput{Name: "Acme Ltd", Region: "us"}))
	site := must[api.Site](t)(s.CreateSite(ctx, api.SiteInput{Name: "London", Timezone: "Europe/London"}))
	site = must[api.Site](t)(s.UpdateSite(ctx, site.ID, 1, api.SiteInput{Name: "London HQ", Address: "1 Way", Timezone: "UTC"}))
	b := must[api.Building](t)(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "B1"}))
	b = must[api.Building](t)(s.UpdateBuilding(ctx, b.ID, 1, api.BuildingInput{Name: "B2"}))
	f := must[api.Floor](t)(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "G", Ordinal: 0}))
	f = must[api.Floor](t)(s.UpdateFloor(ctx, f.ID, 1, api.FloorInput{Name: "Ground", Ordinal: 1}))
	f = must[api.Floor](t)(s.AssignPlan(ctx, f.ID, f.Version, "p1", true))
	f = must[api.Floor](t)(s.AssignPlan(ctx, f.ID, f.Version, "p1", false))
	f = must[api.Floor](t)(s.UnassignPlan(ctx, f.ID, f.Version, "p1"))
	m(s.DeleteFloor(ctx, f.ID, f.Version))
	m(s.DeleteBuilding(ctx, b.ID, b.Version))
	m(s.DeleteSite(ctx, site.ID, site.Version))
	// A refused change has no event.
	if _, err := s.CreateSite(ctx, api.SiteInput{}); err == nil {
		t.Fatal("an invalid site")
	}

	cat, err := kernel.NewEventCatalogue(api.EventTypes())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"organisation.updated: Sam renamed the organisation from Acme to Acme Ltd",
		"organisation.updated: Sam changed the organisation's region",
		"site.created: Sam created the site London",
		"site.updated: Sam changed the site London",
		"building.created: Sam created the building B1 at London",
		"building.updated: Sam renamed the building B1",
		"floor.created: Sam created the floor G in B1",
		"floor.updated: Sam changed the floor G; it is now level 1",
		"floor.plan_assigned: Sam put Plan 1 on G as the plan people see",
		"floor.plan_assigned: Sam put Plan 1 on G",
		"floor.plan_unassigned: Sam took Plan 1 off G",
		"floor.deleted: Sam deleted the floor Ground",
		"building.deleted: Sam deleted the building B2",
		"site.deleted: Sam deleted the site London HQ",
	}
	if len(rec.drafts) != len(want) {
		t.Fatalf("%d events, want %d", len(rec.drafts), len(want))
	}
	names := named{site.ID: "London", b.ID: "B1", f.ID: "G", "p1": "Plan 1"}
	for i, d := range rec.drafts {
		data, _ := json.Marshal(d.Data)
		e := kernel.Event{Type: d.Type, Data: data}
		got := strings.TrimSuffix(strings.TrimPrefix(d.Type, "spaceweave.places."), ".v1") + ": " + cat.Render(names, e)
		if got != want[i] {
			t.Errorf("event %d: %q, want %q", i, got, want[i])
		}
		if d.Source != "/places" || d.Subject == "" {
			t.Errorf("event %d: %+v", i, d)
		}
	}
	var updated api.PlaceEvent
	data, _ := json.Marshal(rec.drafts[3].Data)
	if json.Unmarshal(data, &updated) != nil || *updated.Name != "London HQ" || *updated.Previous.Name != "London" ||
		*updated.Timezone != "UTC" || updated.Previous.Timezone == nil {
		t.Fatalf("site update %s", data)
	}
	if !strings.HasPrefix(string(rec.drafts[6].Subject), "srn:spaceweave:places::site/"+site.ID+"/building/"+b.ID+"/floor/") {
		t.Fatalf("floor subject %s", rec.drafts[6].Subject)
	}
	if deletedName := (api.PlaceEvent{Floor: "x"}); cat.Render(named{}, kernel.Event{Type: api.EventFloorDeleted.Type, Data: mustJSON(deletedName)}) != "Sam deleted the floor x" {
		t.Fatal("a nameless deletion")
	}

	// The change stands when its event can't be recorded; the log says so.
	var logged bytes.Buffer
	s.UsePublisher(&recorder{err: errors.New("outbox down")}, slog.New(slog.NewTextHandler(&logged, nil)))
	if _, err := s.CreateSite(ctx, api.SiteInput{Name: "Paris", Timezone: "Europe/Paris"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "not recorded as an event") {
		t.Fatalf("log %q", logged.String())
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
