// Package store keeps the places in a file beside the plans. It implements
// api.Service and api.Editor.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/workplace/api"
	"github.com/weaveplatform/spaceweave/internal/workplace/core"
)

// File is the places, in the output folder. The leading dot keeps the
// portal from serving it (portal.go refuses dotfiles); the page reads the
// places through the API.
const File = ".workplace.json"

// Store is the places' storage. One Store per output folder: every read
// and write holds its in-memory lock, so no reader ever has the file open
// while it is replaced (which Windows refuses).
type Store struct {
	path   string
	org    api.OrganisationInput
	now    func() time.Time
	mu     sync.Mutex
	events kernel.Publisher
	log    *slog.Logger
}

// errVersion is a places file from a later Spaceweave: reading it as this
// one's would drop what it doesn't know at the next save.
var errVersion = errors.New("unknown file version")

var (
	_ api.Service = (*Store)(nil)
	_ api.Editor  = (*Store)(nil)
)

// file is File's content.
type file struct {
	Version int `json:"version"`
	api.Places
}

// New keeps the places for the output folder dir. org names the
// organisation until an operator renames it; it must be valid.
func New(dir string, org api.OrganisationInput) (*Store, error) {
	if p := core.CheckOrganisation(org); len(p) > 0 {
		return nil, fmt.Errorf("organisation: %w", &api.InvalidError{Kind: api.ErrInvalid, Problems: p})
	}
	return &Store{
		path: filepath.Join(dir, File), org: org, now: time.Now, events: kernel.Discard,
		log: slog.New(slog.DiscardHandler),
	}, nil
}

// UsePublisher records each change as an event, logging to log when one
// can't be.
//
// The places are a file, not tables in the outbox's database, so there is
// no transaction to share: each event is published straight after the
// file is replaced. If the server stops between the two, or the outbox
// can't be written, the change stands with no event. A fake transaction
// would hide that, not close it.
func (s *Store) UsePublisher(p kernel.Publisher, log *slog.Logger) {
	s.events, s.log = p, log
}

// changed is change, then the event fn describes, once the file is saved.
func (s *Store) changed(ctx context.Context, fn func(*api.Places) (kernel.Draft, error)) error {
	var d kernel.Draft
	if err := s.change(func(p *api.Places) error {
		var err error
		d, err = fn(p)
		return err
	}); err != nil {
		return err
	}
	if err := s.events.Publish(ctx, d); err != nil {
		s.log.Warn("a change to the places was saved but not recorded as an event", "type", d.Type, "err", err)
	}
	return nil
}

func siteSRN(p *api.Places, id string) kernel.SRN {
	return p.Kernel().PlaceSRN(kernel.Place{Kind: kernel.PlaceSite, ID: id})
}

func buildingSRN(p *api.Places, id string) kernel.SRN {
	return p.Kernel().PlaceSRN(kernel.Place{Kind: kernel.PlaceBuilding, ID: id})
}

func floorSRN(p *api.Places, id string) kernel.SRN {
	return p.Kernel().PlaceSRN(kernel.Place{Kind: kernel.PlaceFloor, ID: id})
}

func siteFields(was, now api.SiteInput) (api.PlaceFields, *api.PlaceFields) {
	var after, before api.PlaceFields
	kernel.Changed(was.Name, now.Name, &after.Name, &before.Name)
	kernel.Changed(was.Address, now.Address, &after.Address, &before.Address)
	kernel.Changed(was.Timezone, now.Timezone, &after.Timezone, &before.Timezone)
	return after, &before
}

// Places is everything.
func (s *Store) Places(context.Context) (api.Places, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// read loads the file, or the configured organisation alone before the
// first change. A file that can't be read is an error, never an empty
// workplace: the next save would otherwise wipe every place.
func (s *Store) read() (api.Places, error) {
	empty := api.Places{
		Organisation: api.Organisation{ID: api.OrganisationID, Name: s.org.Name, Region: s.org.Region, Version: 1},
		Sites:        []api.Site{}, Buildings: []api.Building{}, Floors: []api.Floor{},
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return api.Places{}, fmt.Errorf("read places: %w", err)
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return api.Places{}, fmt.Errorf("read places %s: %w", s.path, err)
	}
	if f.Version != 1 {
		return api.Places{}, fmt.Errorf("read places %s: %w %d", s.path, errVersion, f.Version)
	}
	p := f.Places
	if p.Organisation.ID == "" {
		p.Organisation = empty.Organisation
	}
	p.Sites = nonNil(p.Sites)
	p.Buildings = nonNil(p.Buildings)
	p.Floors = nonNil(p.Floors)
	for i := range p.Floors {
		p.Floors[i].Plans = nonNil(p.Floors[i].Plans)
	}
	return p, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// change applies fn to the places under the lock and saves the result.
func (s *Store) change(fn func(*api.Places) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.read()
	if err != nil {
		return err
	}
	if err := fn(&p); err != nil {
		return err
	}
	data, err := json.MarshalIndent(file{Version: 1, Places: p}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode places: %w", err)
	}
	return writeFile(s.path, append(data, '\n'))
}

// UpdateOrganisation renames the organisation or changes its region.
func (s *Store) UpdateOrganisation(ctx context.Context, basedOn int, in api.OrganisationInput) (api.Organisation, error) {
	var out api.Organisation
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		if err := current(p.Organisation.Version, basedOn); err != nil {
			return kernel.Draft{}, err
		}
		if err := invalid(core.CheckOrganisation(in)); err != nil {
			return kernel.Draft{}, err
		}
		var d api.OrganisationUpdated
		kernel.Changed(p.Organisation.Name, in.Name, &d.Name, &d.Previous.Name)
		kernel.Changed(p.Organisation.Region, in.Region, &d.Region, &d.Previous.Region)
		p.Organisation.Name, p.Organisation.Region = in.Name, in.Region
		p.Organisation.Version++
		out = p.Organisation
		return api.EventOrganisationUpdated.Draft(kernel.OrganisationSRN, d), nil
	})
	return out, err
}

// CreateSite adds a site to the organisation.
func (s *Store) CreateSite(ctx context.Context, in api.SiteInput) (api.Site, error) {
	var out api.Site
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		if err := checkSite(p, "", in); err != nil {
			return kernel.Draft{}, err
		}
		out = api.Site{ID: core.NewID(in.Name), OrganisationID: p.Organisation.ID, SiteInput: in, Version: 1}
		p.Sites = append(p.Sites, out)
		return api.EventSiteCreated.Draft(siteSRN(p, out.ID), api.PlaceEvent{Site: out.ID}), nil
	})
	return out, err
}

// UpdateSite changes a site.
func (s *Store) UpdateSite(ctx context.Context, id string, basedOn int, in api.SiteInput) (api.Site, error) {
	var out api.Site
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Sites, id, basedOn, func(x api.Site) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		if err := checkSite(p, id, in); err != nil {
			return kernel.Draft{}, err
		}
		after, before := siteFields(p.Sites[i].SiteInput, in)
		p.Sites[i].SiteInput = in
		p.Sites[i].Version++
		out = p.Sites[i]
		return api.EventSiteUpdated.Draft(siteSRN(p, id), api.PlaceEvent{Site: id, PlaceFields: after, Previous: before}), nil
	})
	return out, err
}

// DeleteSite removes a site that has no buildings.
func (s *Store) DeleteSite(ctx context.Context, id string, basedOn int) error {
	return s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Sites, id, basedOn, func(x api.Site) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		if n := count(p.Buildings, func(b api.Building) bool { return b.SiteID == id }); n > 0 {
			return kernel.Draft{}, inUse("%s has %s; delete them first", p.Sites[i].Name, plural(n, "building"))
		}
		name, srn := p.Sites[i].Name, siteSRN(p, id)
		p.Sites = slices.Delete(p.Sites, i, i+1)
		return api.EventSiteDeleted.Draft(srn, api.PlaceEvent{Site: id, PlaceFields: api.PlaceFields{Name: &name}}), nil
	})
}

// CreateBuilding adds a building to a site.
func (s *Store) CreateBuilding(ctx context.Context, siteID string, in api.BuildingInput) (api.Building, error) {
	var out api.Building
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		if _, ok := p.Site(siteID); !ok {
			return kernel.Draft{}, fmt.Errorf("%w: site %s", api.ErrNotFound, siteID)
		}
		if err := checkBuilding(p, siteID, "", in); err != nil {
			return kernel.Draft{}, err
		}
		out = api.Building{ID: core.NewID(in.Name), SiteID: siteID, BuildingInput: in, Version: 1}
		p.Buildings = append(p.Buildings, out)
		return api.EventBuildingCreated.Draft(buildingSRN(p, out.ID), api.PlaceEvent{Site: siteID, Building: out.ID}), nil
	})
	return out, err
}

// UpdateBuilding renames a building.
func (s *Store) UpdateBuilding(ctx context.Context, id string, basedOn int, in api.BuildingInput) (api.Building, error) {
	var out api.Building
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Buildings, id, basedOn, func(x api.Building) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		if err := checkBuilding(p, p.Buildings[i].SiteID, id, in); err != nil {
			return kernel.Draft{}, err
		}
		d := api.PlaceEvent{Site: p.Buildings[i].SiteID, Building: id, Previous: &api.PlaceFields{}}
		kernel.Changed(p.Buildings[i].Name, in.Name, &d.Name, &d.Previous.Name)
		p.Buildings[i].BuildingInput = in
		p.Buildings[i].Version++
		out = p.Buildings[i]
		return api.EventBuildingUpdated.Draft(buildingSRN(p, id), d), nil
	})
	return out, err
}

// DeleteBuilding removes a building that has no floors.
func (s *Store) DeleteBuilding(ctx context.Context, id string, basedOn int) error {
	return s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Buildings, id, basedOn, func(x api.Building) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		if n := count(p.Floors, func(f api.Floor) bool { return f.BuildingID == id }); n > 0 {
			return kernel.Draft{}, inUse("%s has %s; delete them first", p.Buildings[i].Name, plural(n, "floor"))
		}
		b, srn := p.Buildings[i], buildingSRN(p, id)
		p.Buildings = slices.Delete(p.Buildings, i, i+1)
		return api.EventBuildingDeleted.Draft(srn, api.PlaceEvent{
			Site: b.SiteID, Building: id,
			PlaceFields: api.PlaceFields{Name: &b.Name},
		}), nil
	})
}

// CreateFloor adds a floor to a building.
func (s *Store) CreateFloor(ctx context.Context, buildingID string, in api.FloorInput) (api.Floor, error) {
	var out api.Floor
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		if _, ok := p.Building(buildingID); !ok {
			return kernel.Draft{}, fmt.Errorf("%w: building %s", api.ErrNotFound, buildingID)
		}
		if err := checkFloor(p, buildingID, "", in); err != nil {
			return kernel.Draft{}, err
		}
		out = api.Floor{ID: core.NewID(in.Name), BuildingID: buildingID, FloorInput: in, Plans: []api.PlanRef{}, Version: 1}
		p.Floors = append(p.Floors, out)
		return api.EventFloorCreated.Draft(floorSRN(p, out.ID), api.PlaceEvent{Building: buildingID, Floor: out.ID}), nil
	})
	return out, err
}

// UpdateFloor renames or renumbers a floor.
func (s *Store) UpdateFloor(ctx context.Context, id string, basedOn int, in api.FloorInput) (api.Floor, error) {
	return s.floor(ctx, id, basedOn, func(p *api.Places, f *api.Floor) (kernel.Draft, error) {
		if err := checkFloor(p, f.BuildingID, id, in); err != nil {
			return kernel.Draft{}, err
		}
		d := api.PlaceEvent{Building: f.BuildingID, Floor: id, Previous: &api.PlaceFields{}}
		kernel.Changed(f.Name, in.Name, &d.Name, &d.Previous.Name)
		kernel.Changed(f.Ordinal, in.Ordinal, &d.Ordinal, &d.Previous.Ordinal)
		f.FloorInput = in
		return api.EventFloorUpdated.Draft(floorSRN(p, id), d), nil
	})
}

// DeleteFloor removes a floor that has no plans.
func (s *Store) DeleteFloor(ctx context.Context, id string, basedOn int) error {
	return s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Floors, id, basedOn, func(x api.Floor) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		if n := len(p.Floors[i].Plans); n > 0 {
			return kernel.Draft{}, inUse("%s has %s; unassign them first", p.Floors[i].Name, plural(n, "floor plan"))
		}
		f, srn := p.Floors[i], floorSRN(p, id)
		p.Floors = slices.Delete(p.Floors, i, i+1)
		return api.EventFloorDeleted.Draft(srn, api.PlaceEvent{
			Building: f.BuildingID, Floor: id,
			PlaceFields: api.PlaceFields{Name: &f.Name},
		}), nil
	})
}

// AssignPlan puts a plan on a floor and, with current, makes it current.
func (s *Store) AssignPlan(ctx context.Context, floorID string, basedOn int, planID string, current bool) (api.Floor, error) {
	return s.floor(ctx, floorID, basedOn, func(p *api.Places, f *api.Floor) (kernel.Draft, error) {
		if other, ok := p.FloorOf(planID); ok && other.ID != floorID {
			return kernel.Draft{}, &api.ConflictError{Kind: api.ErrAssigned, Detail: fmt.Sprintf("the plan is on %s; unassign it there first", other.Name)}
		}
		if !slices.ContainsFunc(f.Plans, func(r api.PlanRef) bool { return r.ID == planID }) {
			if len(f.Plans) >= core.MaxFloorPlans {
				return kernel.Draft{}, inUse("%s has %d floor plans, the most a floor may have; unassign some first", f.Name, len(f.Plans))
			}
			f.Plans = slices.Insert(f.Plans, 0, api.PlanRef{ID: planID, AssignedAt: s.now().UTC()})
		}
		if current {
			f.Current = planID
		}
		return api.EventPlanAssigned.Draft(floorSRN(p, floorID), api.PlanAssignment{Floor: floorID, Plan: planID, Current: current}), nil
	})
}

// UnassignPlan takes a plan off a floor. A floor whose current plan goes
// shows nothing until another is made current: guessing the previous one
// could show people a plan nobody chose.
func (s *Store) UnassignPlan(ctx context.Context, floorID string, basedOn int, planID string) (api.Floor, error) {
	return s.floor(ctx, floorID, basedOn, func(p *api.Places, f *api.Floor) (kernel.Draft, error) {
		i := slices.IndexFunc(f.Plans, func(r api.PlanRef) bool { return r.ID == planID })
		if i < 0 {
			return kernel.Draft{}, fmt.Errorf("%w: plan %s is not on %s", api.ErrNotFound, planID, f.Name)
		}
		f.Plans = slices.Delete(f.Plans, i, i+1)
		if f.Current == planID {
			f.Current = ""
		}
		return api.EventPlanUnassigned.Draft(floorSRN(p, floorID), api.PlanAssignment{Floor: floorID, Plan: planID}), nil
	})
}

// floor changes one floor, bumping its version.
func (s *Store) floor(ctx context.Context, id string, basedOn int,
	fn func(*api.Places, *api.Floor) (kernel.Draft, error),
) (api.Floor, error) {
	var out api.Floor
	err := s.changed(ctx, func(p *api.Places) (kernel.Draft, error) {
		i, err := at(p.Floors, id, basedOn, func(x api.Floor) (string, int) { return x.ID, x.Version })
		if err != nil {
			return kernel.Draft{}, err
		}
		f := p.Floors[i]
		f.Plans = slices.Clone(f.Plans)
		d, err := fn(p, &f)
		if err != nil {
			return kernel.Draft{}, err
		}
		f.Version++
		p.Floors[i] = f
		out = f
		return d, nil
	})
	return out, err
}

// at finds a record by id and checks it is the version the change was
// made against.
func at[T any](items []T, id string, basedOn int, key func(T) (string, int)) (int, error) {
	i := slices.IndexFunc(items, func(x T) bool { k, _ := key(x); return k == id })
	if i < 0 {
		return -1, fmt.Errorf("%w: %s", api.ErrNotFound, id)
	}
	_, v := key(items[i])
	return i, current(v, basedOn)
}

func current(version, basedOn int) error {
	if version != basedOn {
		return api.ErrStale
	}
	return nil
}

func checkSite(p *api.Places, id string, in api.SiteInput) error {
	problems := core.CheckSite(in)
	if slices.ContainsFunc(p.Sites, func(s api.Site) bool { return s.ID != id && core.Same(s.Name, in.Name) }) {
		problems = append(problems, fmt.Sprintf("there is already a site called %s", in.Name))
	}
	return invalid(problems)
}

func checkBuilding(p *api.Places, siteID, id string, in api.BuildingInput) error {
	problems := core.CheckBuilding(in)
	if slices.ContainsFunc(p.Buildings, func(b api.Building) bool {
		return b.SiteID == siteID && b.ID != id && core.Same(b.Name, in.Name)
	}) {
		problems = append(problems, fmt.Sprintf("the site already has a building called %s", in.Name))
	}
	return invalid(problems)
}

func checkFloor(p *api.Places, buildingID, id string, in api.FloorInput) error {
	problems := core.CheckFloor(in)
	for _, f := range p.Floors {
		if f.BuildingID != buildingID || f.ID == id {
			continue
		}
		if core.Same(f.Name, in.Name) {
			problems = append(problems, fmt.Sprintf("the building already has a floor called %s", in.Name))
		}
		if f.Ordinal == in.Ordinal {
			problems = append(problems, fmt.Sprintf("%s already has ordinal %d", f.Name, in.Ordinal))
		}
	}
	return invalid(problems)
}

func invalid(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return &api.InvalidError{Kind: api.ErrInvalid, Problems: problems}
}

func inUse(format string, args ...any) error {
	return &api.ConflictError{Kind: api.ErrInUse, Detail: fmt.Sprintf(format, args...)}
}

func count[T any](items []T, match func(T) bool) int {
	n := 0
	for _, x := range items {
		if match(x) {
			n++
		}
	}
	return n
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// writeFile replaces path in one step, so a crash leaves the old places or
// the new, never part of either.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".workplace-*.tmp")
	if err != nil {
		return fmt.Errorf("save places: %w", err)
	}
	defer os.Remove(f.Name()) //nolint:errcheck // gone once renamed
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("save places: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("save places: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("save places: %w", err)
	}
	return nil
}
