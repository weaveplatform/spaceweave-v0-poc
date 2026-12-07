package cli

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	application "github.com/weaveplatform/spaceweave/internal/app"
	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/floorplans"
	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/identity"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	wp "github.com/weaveplatform/spaceweave/internal/workplace/api"
	wpstore "github.com/weaveplatform/spaceweave/internal/workplace/store"
)

// demoSeed is the demonstration's people; everything else it makes is
// fixed in code, so the file holds only what someone signs in with.
type demoSeed struct {
	People []identity.DemoPerson `yaml:"people"`
}

// Seed file emails the scenario gives access to. They must match
// demo/acme-b.yaml.
const (
	demoSam   = "sam@acme.example"
	demoPriya = "priya@acme.example"
	demoRaj   = "raj@acme.example"
	demoMia   = "mia@acme.example"
)

func demoCmd(app App, f *flags) *cobra.Command {
	return &cobra.Command{
		Use:   "demo SEED-FILE",
		Short: "Fill a throwaway installation with the Acme access demonstration",
		Long: "Creates the sites London and Manchester, buildings B1 and M1, floors L3 and G with approved " +
			"plans, the people in SEED-FILE, and the relationships between them. It traces with the built-in " +
			"tracer whatever the configuration says, and running it again changes nothing but renewing the " +
			"reviewer's expiry. For a throwaway installation only: the people get the seed file's passwords.",
		Args: usageArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var seed demoSeed
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("read seed: %w", err)
			}
			dec := yaml.NewDecoder(bytes.NewReader(raw))
			dec.KnownFields(true)
			if err := dec.Decode(&seed); err != nil {
				return fmt.Errorf("%w: seed %s: %w", ErrUsage, args[0], err)
			}
			c, err := f.load(cmd, app)
			if err != nil {
				return err
			}
			// The demonstration must run without an API key.
			c.Tracer = config.TracerAuto
			return runDemo(cmd.Context(), app, f, c, seed)
		},
	}
}

func runDemo(ctx context.Context, app App, f *flags, c config.Config, seed demoSeed) error {
	log := f.logger(app)
	places, err := application.OpenWorkplace(c)
	if err != nil {
		return err //nolint:wrapcheck // names the problem with the organisation
	}
	m, err := newModule(app, c, log)
	if err != nil {
		return err
	}
	dbs, err := application.OpenDatabases(ctx, c, app.schemas(), log)
	if err != nil {
		return err //nolint:wrapcheck // names the database and the migration
	}
	defer func() { _ = dbs.Close() }()
	people, err := application.OpenIdentity(dbs, log)
	if err != nil {
		return err //nolint:wrapcheck // says what identity lacks
	}

	at, err := demoPlaces(ctx, places)
	if err != nil {
		return err
	}
	plans, err := demoPlans(ctx, m)
	if err != nil {
		return err
	}
	for floor, plan := range map[string]string{at.l3: plans.l3, at.g: plans.g} {
		f, _ := mustPlaces(ctx, places).Floor(floor)
		if f.Current != plan {
			if _, err := places.AssignPlan(ctx, floor, f.Version, plan, true); err != nil {
				return fmt.Errorf("assign plan: %w", err)
			}
		}
	}
	ids, err := people.DemoPeople(ctx, seed.People)
	if err != nil {
		return err //nolint:wrapcheck // names the person
	}
	for _, email := range []string{demoSam, demoPriya, demoRaj, demoMia} {
		if ids[email] == "" {
			return fmt.Errorf("%w: the seed file has no %s", ErrUsage, email)
		}
	}
	if err := application.SyncPlaceParents(ctx, places, people); err != nil {
		return err //nolint:wrapcheck // names what failed
	}
	user := func(email string) string { return idapi.TypeUser + ":" + ids[email] }
	soon := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	const group = "group:london-facilities"
	tuples := []idapi.Tuple{
		{Object: idapi.OrganisationObject, Relation: idapi.RoleAdministrator, Subject: user(demoSam)},
		{Object: group, Relation: idapi.RelMember, Subject: user(demoPriya)},
		{Object: "site:" + at.london, Relation: idapi.RoleAdministrator, Subject: group + "#" + idapi.RelMember},
		{Object: "floor:" + at.l3, Relation: idapi.RoleEditor, Subject: user(demoRaj)},
		{Object: "site:" + at.manchester, Relation: idapi.RoleViewer, Subject: user(demoMia)},
		{Object: "floor:" + at.g, Relation: idapi.RoleReviewer, Subject: user(demoMia), ValidUntil: &soon},
	}
	if err := people.DemoRelate(ctx, tuples); err != nil {
		return err //nolint:wrapcheck // names the relationship
	}
	if err := people.DemoOwn(ctx, ids[demoPriya], idapi.TypePlan+":"+plans.draft); err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	_, _ = fmt.Fprintf(app.Stdout, "Acme demonstration ready. Sign in with the people in the seed file:\n"+
		"  %s  organisation administrator\n"+
		"  %s  london-facilities group: administrator on London; owns draft plan %s\n"+
		"  %s  editor on floor L3 only\n"+
		"  %s  viewer on Manchester; reviewer on floor G until %s\n",
		demoSam, demoPriya, plans.draft, demoRaj, demoMia, soon.Format(time.RFC3339))
	return nil
}

type demoAt struct{ london, manchester, l3, g string }

func mustPlaces(ctx context.Context, s *wpstore.Store) wp.Places {
	p, _ := s.Places(ctx)
	return p
}

// demoPlaces finds or makes each place by name, so a second run reuses
// the first's.
func demoPlaces(ctx context.Context, s *wpstore.Store) (demoAt, error) {
	p, err := s.Places(ctx)
	if err != nil {
		return demoAt{}, fmt.Errorf("places: %w", err)
	}
	site := func(name string) (string, error) {
		for _, x := range p.Sites {
			if x.Name == name {
				return x.ID, nil
			}
		}
		x, err := s.CreateSite(ctx, wp.SiteInput{Name: name, Timezone: "Europe/London"})
		return x.ID, err //nolint:wrapcheck // wrapped below
	}
	building := func(siteID, name string) (string, error) {
		for _, x := range p.Buildings {
			if x.SiteID == siteID && x.Name == name {
				return x.ID, nil
			}
		}
		x, err := s.CreateBuilding(ctx, siteID, wp.BuildingInput{Name: name})
		return x.ID, err //nolint:wrapcheck // wrapped below
	}
	floor := func(buildingID, name string, ordinal int) (string, error) {
		for _, x := range p.Floors {
			if x.BuildingID == buildingID && x.Name == name {
				return x.ID, nil
			}
		}
		x, err := s.CreateFloor(ctx, buildingID, wp.FloorInput{Name: name, Ordinal: ordinal})
		return x.ID, err //nolint:wrapcheck // wrapped below
	}
	var at demoAt
	var b1, m1 string
	steps := []func() error{
		func() (err error) { at.london, err = site("London"); return },
		func() (err error) { at.manchester, err = site("Manchester"); return },
		func() (err error) { b1, err = building(at.london, "B1"); return },
		func() (err error) { m1, err = building(at.manchester, "M1"); return },
		func() (err error) { at.l3, err = floor(b1, "L3", 3); return },
		func() (err error) { at.g, err = floor(m1, "G", 0); return },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return demoAt{}, fmt.Errorf("places: %w", err)
		}
	}
	return at, nil
}

type demoPlanIDs struct{ l3, g, draft string }

// demoPlans traces three made-up floors: two approved for the floors, and
// a third left a draft for its owner.
func demoPlans(ctx context.Context, m *floorplans.Module) (demoPlanIDs, error) {
	dir, err := os.MkdirTemp("", "spaceweave-demo-")
	if err != nil {
		return demoPlanIDs{}, fmt.Errorf("demo plans: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	var ids [3]string
	for i, name := range []string{"acme-london-l3.png", "acme-manchester-g.png", "acme-priya-draft.png"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, demoFloor(i+2), 0o600); err != nil {
			return demoPlanIDs{}, fmt.Errorf("demo plans: %w", err)
		}
		e, _, err := m.Trace(ctx, path)
		if err != nil {
			return demoPlanIDs{}, fmt.Errorf("trace %s: %w", name, err)
		}
		if i < 2 && e.Status == api.Draft {
			if _, _, err := m.Plans().Review(e.ID, api.Approve, "demo"); err != nil {
				return demoPlanIDs{}, fmt.Errorf("approve %s: %w", name, err)
			}
		}
		ids[i] = e.ID
	}
	return demoPlanIDs{l3: ids[0], g: ids[1], draft: ids[2]}, nil
}

// demoFloor draws a floor of rooms rooms side by side along a corridor,
// black walls on white, so each demo plan is a different image.
func demoFloor(rooms int) []byte {
	const w, h, wall = 1200, 800, 8
	img := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	ink := image.NewUniform(color.Black)
	line := func(x0, y0, x1, y1 int) {
		draw.Draw(img, image.Rect(x0, y0, x1+wall, y1+wall), ink, image.Point{}, draw.Src)
	}
	left, top, right, bottom, corridor := 100, 100, 1100, 700, 500
	line(left, top, right, top)
	line(left, bottom, right, bottom)
	line(left, top, left, bottom)
	line(right, top, right, bottom)
	line(left, corridor, right, corridor)
	step := (right - left) / rooms
	for i := 1; i < rooms; i++ {
		line(left+i*step, top, left+i*step, corridor)
	}
	// A doorway into each room from the corridor.
	for i := range rooms {
		x := left + i*step + step/2
		draw.Draw(img, image.Rect(x-30, corridor, x+30, corridor+wall), image.NewUniform(color.White), image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
