package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/workplace/api"
)

var ctx = context.Background()

func open(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir(), api.OrganisationInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }
	return s
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestUnitNewChecksTheOrganisation(t *testing.T) {
	if _, err := New(t.TempDir(), api.OrganisationInput{}); !errors.Is(err, api.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestUnitPlacesBeforeAnyChange(t *testing.T) {
	p := must[api.Places](t)(open(t).Places(ctx))
	if p.Organisation.ID != api.OrganisationID || p.Organisation.Name != "Acme" || p.Organisation.Version != 1 ||
		p.Sites == nil || p.Buildings == nil || p.Floors == nil {
		t.Fatalf("%+v", p)
	}
}

func TestUnitHierarchy(t *testing.T) {
	s := open(t)
	org := must[api.Organisation](t)(s.UpdateOrganisation(ctx, 1, api.OrganisationInput{Name: "Acme Ltd", Region: "eu-west"}))
	if org.Version != 2 || org.Name != "Acme Ltd" {
		t.Fatalf("%+v", org)
	}
	site := must[api.Site](t)(s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "Europe/London"}))
	building := must[api.Building](t)(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "Tower A"}))
	floor := must[api.Floor](t)(s.CreateFloor(ctx, building.ID, api.FloorInput{Name: "Level 1", Ordinal: 1}))
	if !strings.HasPrefix(site.ID, "hq-") || site.OrganisationID != api.OrganisationID || site.Version != 1 ||
		building.SiteID != site.ID || floor.BuildingID != building.ID || floor.Plans == nil {
		t.Fatalf("%+v %+v %+v", site, building, floor)
	}

	site = must[api.Site](t)(s.UpdateSite(ctx, site.ID, 1, api.SiteInput{Name: "Head office", Timezone: "Europe/Paris"}))
	building = must[api.Building](t)(s.UpdateBuilding(ctx, building.ID, 1, api.BuildingInput{Name: "Tower B"}))
	floor = must[api.Floor](t)(s.UpdateFloor(ctx, floor.ID, 1, api.FloorInput{Name: "Level 2", Ordinal: 2}))
	if site.Version != 2 || site.Timezone != "Europe/Paris" || building.Name != "Tower B" || floor.Ordinal != 2 {
		t.Fatalf("%+v %+v %+v", site, building, floor)
	}

	// The file is what a fresh store reads.
	again, err := New(filepath.Dir(s.path), api.OrganisationInput{Name: "Ignored"})
	if err != nil {
		t.Fatal(err)
	}
	p := must[api.Places](t)(again.Places(ctx))
	if p.Organisation.Name != "Acme Ltd" || len(p.Sites) != 1 || len(p.Buildings) != 1 || len(p.Floors) != 1 {
		t.Fatalf("%+v", p)
	}

	// Deletes go bottom up.
	if err := s.DeleteSite(ctx, site.ID, 2); !errors.Is(err, api.ErrInUse) || !strings.Contains(err.Error(), "Head office has 1 building;") {
		t.Fatal(err)
	}
	if err := s.DeleteBuilding(ctx, building.ID, 2); !errors.Is(err, api.ErrInUse) || !strings.Contains(err.Error(), "1 floor;") {
		t.Fatal(err)
	}
	if err := s.DeleteFloor(ctx, floor.ID, 1); !errors.Is(err, api.ErrStale) {
		t.Fatal(err)
	}
	for _, del := range []func() error{
		func() error { return s.DeleteFloor(ctx, floor.ID, 2) },
		func() error { return s.DeleteBuilding(ctx, building.ID, 2) },
		func() error { return s.DeleteSite(ctx, site.ID, 2) },
	} {
		if err := del(); err != nil {
			t.Fatal(err)
		}
	}
	if p := must[api.Places](t)(s.Places(ctx)); len(p.Sites)+len(p.Buildings)+len(p.Floors) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestUnitPlans(t *testing.T) {
	s := open(t)
	site := must[api.Site](t)(s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "UTC"}))
	b := must[api.Building](t)(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "A"}))
	l1 := must[api.Floor](t)(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "L1", Ordinal: 1}))
	l2 := must[api.Floor](t)(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "L2", Ordinal: 2}))

	l1 = must[api.Floor](t)(s.AssignPlan(ctx, l1.ID, 1, "old", true))
	l1 = must[api.Floor](t)(s.AssignPlan(ctx, l1.ID, 2, "new", false))
	if l1.Current != "old" || len(l1.Plans) != 2 || l1.Plans[0].ID != "new" || l1.Plans[0].AssignedAt.IsZero() || l1.Version != 3 {
		t.Fatalf("%+v", l1)
	}
	// Making an assigned plan current doesn't assign it twice.
	l1 = must[api.Floor](t)(s.AssignPlan(ctx, l1.ID, 3, "new", true))
	if l1.Current != "new" || len(l1.Plans) != 2 {
		t.Fatalf("%+v", l1)
	}
	if _, err := s.AssignPlan(ctx, l2.ID, 1, "new", false); !errors.Is(err, api.ErrAssigned) || !strings.Contains(err.Error(), "on L1") {
		t.Fatal(err)
	}
	if err := s.DeleteFloor(ctx, l1.ID, 4); !errors.Is(err, api.ErrInUse) || !strings.Contains(err.Error(), "2 floor plans") {
		t.Fatal(err)
	}
	if p := must[api.Places](t)(s.Places(ctx)); func() bool { f, ok := p.FloorOf("old"); return !ok || f.ID != l1.ID }() {
		t.Fatal("FloorOf")
	}

	l1 = must[api.Floor](t)(s.UnassignPlan(ctx, l1.ID, 4, "new"))
	if l1.Current != "" || len(l1.Plans) != 1 {
		t.Fatalf("unassigning the current plan leaves none current: %+v", l1)
	}
	if _, err := s.UnassignPlan(ctx, l1.ID, 5, "new"); !errors.Is(err, api.ErrNotFound) {
		t.Fatal(err)
	}
	l1 = must[api.Floor](t)(s.UnassignPlan(ctx, l1.ID, 5, "old"))
	// Now it may move.
	if _, err := s.AssignPlan(ctx, l2.ID, 1, "new", false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFloor(ctx, l1.ID, 6); err != nil {
		t.Fatal(err)
	}
}

func TestUnitFloorPlanLimit(t *testing.T) {
	s := open(t)
	site := must[api.Site](t)(s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "UTC"}))
	b := must[api.Building](t)(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "A"}))
	f := must[api.Floor](t)(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "L1", Ordinal: 1}))
	plans := make([]api.PlanRef, 200)
	for i := range plans {
		plans[i].ID = string(rune('a'+i%26)) + strings.Repeat("x", i/26)
	}
	if err := s.change(func(p *api.Places) error { p.Floors[0].Plans = plans; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignPlan(ctx, f.ID, 1, "one-too-many", false); !errors.Is(err, api.ErrInUse) {
		t.Fatal(err)
	}
}

func TestUnitRefusals(t *testing.T) {
	s := open(t)
	site := must[api.Site](t)(s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "UTC"}))
	b := must[api.Building](t)(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "A"}))
	f := must[api.Floor](t)(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "L1", Ordinal: 1}))
	for name, c := range map[string]struct {
		err  error
		want error
		text string
	}{
		"org stale":         {second(s.UpdateOrganisation(ctx, 9, api.OrganisationInput{Name: "X"})), api.ErrStale, ""},
		"org invalid":       {second(s.UpdateOrganisation(ctx, 1, api.OrganisationInput{})), api.ErrInvalid, "name is required"},
		"site twin":         {second(s.CreateSite(ctx, api.SiteInput{Name: "hq", Timezone: "UTC"})), api.ErrInvalid, "already a site called hq"},
		"site invalid":      {second(s.CreateSite(ctx, api.SiteInput{Name: "North"})), api.ErrInvalid, "timezone"},
		"site missing":      {second(s.UpdateSite(ctx, "nope", 1, api.SiteInput{Name: "X", Timezone: "UTC"})), api.ErrNotFound, ""},
		"site stale":        {second(s.UpdateSite(ctx, site.ID, 2, api.SiteInput{Name: "X", Timezone: "UTC"})), api.ErrStale, ""},
		"site update bad":   {second(s.UpdateSite(ctx, site.ID, 1, api.SiteInput{Name: "X"})), api.ErrInvalid, ""},
		"site delete gone":  {s.DeleteSite(ctx, "nope", 1), api.ErrNotFound, ""},
		"building no site":  {second(s.CreateBuilding(ctx, "nope", api.BuildingInput{Name: "B"})), api.ErrNotFound, ""},
		"building twin":     {second(s.CreateBuilding(ctx, site.ID, api.BuildingInput{Name: "a"})), api.ErrInvalid, "already has a building"},
		"building stale":    {second(s.UpdateBuilding(ctx, b.ID, 3, api.BuildingInput{Name: "B"})), api.ErrStale, ""},
		"building bad":      {second(s.UpdateBuilding(ctx, b.ID, 1, api.BuildingInput{})), api.ErrInvalid, ""},
		"building del gone": {s.DeleteBuilding(ctx, "nope", 1), api.ErrNotFound, ""},
		"floor no building": {second(s.CreateFloor(ctx, "nope", api.FloorInput{Name: "L"})), api.ErrNotFound, ""},
		"floor twin":        {second(s.CreateFloor(ctx, b.ID, api.FloorInput{Name: "l1", Ordinal: 1})), api.ErrInvalid, "ordinal 1"},
		"floor stale":       {second(s.UpdateFloor(ctx, f.ID, 7, api.FloorInput{Name: "L"})), api.ErrStale, ""},
		"floor bad":         {second(s.UpdateFloor(ctx, f.ID, 1, api.FloorInput{Name: "L", Ordinal: 999})), api.ErrInvalid, "ordinal"},
		"floor del gone":    {s.DeleteFloor(ctx, "nope", 1), api.ErrNotFound, ""},
		"assign gone":       {second(s.AssignPlan(ctx, "nope", 1, "p", false)), api.ErrNotFound, ""},
	} {
		if !errors.Is(c.err, c.want) || !strings.Contains(c.err.Error(), c.text) {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	// A floor may keep its own name and ordinal.
	if _, err := s.UpdateFloor(ctx, f.ID, 1, api.FloorInput{Name: "L1", Ordinal: 1}); err != nil {
		t.Fatal(err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestUnitBrokenFile(t *testing.T) {
	s := open(t)
	for content, want := range map[string]string{
		"{":                          "unexpected end",
		`{"version":2}`:              "unknown file version 2",
		`{"version":1,"sites":null}`: "",
	} {
		if err := os.WriteFile(s.path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := s.Places(ctx)
		if want == "" {
			if err != nil || p.Organisation.Name != "Acme" || p.Sites == nil {
				t.Fatalf("%s: %+v %v", content, p, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", content, err)
		}
		// A broken file is never overwritten with an empty workplace.
		if _, err := s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "UTC"}); err == nil {
			t.Fatalf("%s: saved over a broken file", content)
		}
	}
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.path, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Places(ctx); err == nil {
		t.Fatal("read a directory")
	}
}

func TestUnitSaveFailures(t *testing.T) {
	s := open(t)
	s.path = filepath.Join(t.TempDir(), "missing", File)
	if _, err := s.CreateSite(ctx, api.SiteInput{Name: "HQ", Timezone: "UTC"}); err == nil || !strings.Contains(err.Error(), "save places") {
		t.Fatal(err)
	}
	// The target is a directory with something in it: the rename fails.
	s = open(t)
	if err := os.MkdirAll(filepath.Join(s.path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(s.path, []byte("{}")); err == nil {
		t.Fatal("renamed over a directory")
	}
}
