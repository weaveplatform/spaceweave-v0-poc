package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// recorder keeps each event with who its context says made it.
type recorder struct {
	events []recorded
	err    error
}

type recorded struct {
	kernel.Draft
	by string
}

func (r *recorder) Publish(ctx context.Context, ds ...kernel.Draft) error {
	if r.err != nil {
		return r.err
	}
	by := kernel.ActorSystem
	if p, ok := kernel.PrincipalFrom(ctx); ok {
		by = p.Ref()
	}
	for _, d := range ds {
		r.events = append(r.events, recorded{d, by})
	}
	return nil
}

func (r *recorder) take() []recorded {
	out := r.events
	r.events = nil
	return out
}

type titles map[string]string

func (n titles) Ref(_, id string) string { return n[id] }
func (titles) SRN(s kernel.SRN) string   { return string(s) }
func (titles) Actor(ref string) string {
	if ref == kernel.ActorSystem {
		return "Spaceweave"
	}
	return "Sam"
}

func TestUnitPlanLifecycleEvents(t *testing.T) {
	s, _ := open(t)
	rec := &recorder{}
	s.UseEvents(Events{Publisher: rec, Locate: func(_ context.Context, id string) kernel.SRN {
		return kernel.SRN("srn:spaceweave:floorplans::site/lon/building/b/floor/g/plan/" + id)
	}})
	sam := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "u1", Kind: kernel.KindUser, Via: kernel.ViaSession})
	as := s.Bind(sam)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e, created, err := as.Ingest(image(t, "Floor 02.dxf", "0\nSECTION\n"))
	if err != nil || !created {
		t.Fatal(err)
	}
	id := e.ID
	claim := func() {
		t.Helper()
		if _, ok, err := s.Claim(t.Context()); err != nil || !ok {
			t.Fatalf("claim %v %v", ok, err)
		}
	}
	claim()
	_, err = s.Converted(t.Context(), id, "source.png", "drawing.svg", nil)
	must(err)
	must(s.Transition(t.Context(), id, Draft, nil))
	_, _, err = as.Review(id, Reject, "the doors are walls")
	must(err)
	claim()
	must(s.Transition(t.Context(), id, Failed, func(e *Entry) { e.Error = "the tracer gave up" }))
	_, _, err = as.Review(id, Retry, "")
	must(err)
	claim()
	n, err := s.Recover(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("recover %d %v", n, err)
	}
	claim()
	must(s.Transition(t.Context(), id, Draft, nil))
	_, _, err = as.Review(id, Retrace, "")
	must(err)
	claim()
	must(s.Transition(t.Context(), id, Draft, nil))
	ref := image(t, "notes.png", "notes")
	got, added, err := as.Attach(id, ref, RoleReference)
	if err != nil || !added {
		t.Fatal(err)
	}
	var sum string
	for _, f := range got.Files {
		if f.Role == RoleReference {
			sum = f.SHA256
		}
	}
	if _, added, _ := as.Attach(id, ref, RoleReference); added {
		t.Fatal("attached twice")
	}
	_, err = as.Detach(id, sum)
	must(err)
	claim()
	must(s.Transition(t.Context(), id, Draft, nil))
	_, _, err = as.Review(id, Approve, "")
	must(err)
	if l, _ := as.List(); len(l) != 1 {
		t.Fatal("list")
	}
	if g, _ := as.Get(id); g.ID != id {
		t.Fatal("get")
	}
	if p, _ := as.PlanOf(image(t, "again.dxf", "0\nSECTION\n")); p.ID != id {
		t.Fatal("plan of")
	}
	must(as.Delete(id))
	if _, _, err := as.Review("nope", Approve, ""); err == nil {
		t.Fatal("reviewed nothing")
	}

	cat, err := kernel.NewEventCatalogue(api.EventTypes())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"user/u1 uploaded: Sam uploaded Floor 02.dxf as a new floor plan",
		"system conversion_started: Spaceweave started converting the drawing of Floor 02",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system submitted: Floor 02 was traced and is ready for review",
		"user/u1 rejected: Sam sent Floor 02 back: the doors are walls",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system failed: Floor 02 couldn't be traced: the tracer gave up",
		"user/u1 retried: Sam tried Floor 02 again",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system requeued: Floor 02 went back in the queue to be traced again",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system submitted: Floor 02 was traced and is ready for review",
		"user/u1 retrace_requested: Sam asked for Floor 02 to be traced again",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system submitted: Floor 02 was traced and is ready for review",
		"user/u1 file_attached: Sam added the reference notes.png to Floor 02",
		"user/u1 file_detached: Sam removed the reference notes.png from Floor 02",
		"system tracing_started: Spaceweave started tracing Floor 02",
		"system submitted: Floor 02 was traced and is ready for review",
		"user/u1 approved: Sam approved Floor 02",
		"user/u1 deleted: Sam deleted the floor plan Floor 02",
	}
	evs := rec.take()
	names := titles{id: "Floor 02"}
	if len(evs) != len(want) {
		for _, e := range evs {
			t.Log(e.Type)
		}
		t.Fatalf("%d events, want %d", len(evs), len(want))
	}
	for i, d := range evs {
		data, _ := json.Marshal(d.Data)
		line := d.by + " " + strings.TrimSuffix(strings.TrimPrefix(d.Type, "spaceweave.floorplans.floor_plan."), ".v1") + ": " +
			cat.Render(names, kernel.Event{Type: d.Type, Actor: d.by, Data: data})
		if line != want[i] {
			t.Errorf("event %d: %q, want %q", i, line, want[i])
		}
		if !strings.HasSuffix(string(d.Subject), "/floor/g/plan/"+id) || d.Source != "/floorplans" {
			t.Errorf("event %d: %+v", i, d.Draft)
		}
	}
	var approved api.PlanEvent
	data, _ := json.Marshal(evs[len(evs)-2].Data)
	if json.Unmarshal(data, &approved) != nil || approved.Status != api.Approved || approved.Previous.Status != api.Draft {
		t.Fatalf("approved %s", data)
	}

	// Without a locator a plan is named as on no floor; without a
	// publisher nothing is recorded; a failure to record is logged and
	// the change stands.
	var logged bytes.Buffer
	s.UseEvents(Events{Publisher: &recorder{err: errors.New("outbox down")}, Log: slog.New(slog.NewTextHandler(&logged, nil))})
	if _, _, err := s.Ingest(image(t, "b.png", "b")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "not recorded as an event") {
		t.Fatalf("log %q", logged.String())
	}
	s.UseEvents(Events{Publisher: rec})
	if _, _, err := s.Ingest(image(t, "c.png", "c")); err != nil {
		t.Fatal(err)
	}
	if evs := rec.take(); len(evs) != 1 || !strings.HasPrefix(string(evs[0].Subject), "srn:spaceweave:floorplans::plan/") {
		t.Fatalf("unplaced %+v", evs)
	}
	s.UseEvents(Events{})
	if _, _, err := s.Ingest(image(t, "d.png", "d")); err != nil {
		t.Fatal(err)
	}
}

func TestUnitEditEvents(t *testing.T) {
	ed, _, e := draft(t)
	rec := &recorder{}
	ed.Store.UseEvents(Events{Publisher: rec})
	ctx := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "u1", Kind: kernel.KindUser, Via: kernel.ViaSession})
	saved, err := ed.SaveEdit(ctx, e.ID, e.UpdatedAt, moved(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.DiscardEdit(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.DiscardEdit(ctx, e.ID); err != nil { // nothing to discard: no event
		t.Fatal(err)
	}
	if _, _, err := ed.PublishEdit(ctx, e.ID, saved.UpdatedAt, moved(4)); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, d := range rec.take() {
		types = append(types, strings.TrimPrefix(d.Type, "spaceweave.floorplans.floor_plan."))
		if d.by != "user/u1" {
			t.Errorf("%s by %s", d.Type, d.by)
		}
	}
	if strings.Join(types, " ") != "edited.v1 edit_discarded.v1 published.v1" {
		t.Fatalf("events %v", types)
	}
}
