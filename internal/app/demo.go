package app

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// ErrNotFresh is a demo asked of a server someone already uses: it would
// mix made-up people and places into real ones.
var ErrNotFresh = errors.New("the demo needs a server nobody has set up yet")

// DemoAccount is one person the demo made, and how they sign in.
type DemoAccount struct {
	Name, Email, Password, Access string
}

// DemoPlaces is the place store the demo fills.
type DemoPlaces interface {
	wpapi.Service
	wpapi.Editor
}

// Demo is what SeedDemo made.
type Demo struct {
	Accounts []DemoAccount
	// Plans are the floor plans it put on floors, by floor name.
	Plans map[string][]string
}

// SeedDemo fills a fresh server with an organisation to try scoped role
// assignments on: two sites, a building on each, three floors, four
// people, and roles held at different places, one of them ending soon.
// plans are floor plans already in the catalogue; they are shared across
// the floors so each person sees some and not others. expiresIn is how long
// the short-lived reviewer assignment lasts.
func SeedDemo(
	ctx context.Context, people *identity.Module, places DemoPlaces, plans []string, expiresIn time.Duration, now time.Time,
) (Demo, error) {
	out := Demo{Plans: map[string][]string{}}
	code, err := people.SetupCode(ctx, "")
	if err != nil {
		return out, fmt.Errorf("demo: %w", err)
	}
	if code == "" {
		return out, ErrNotFresh
	}
	people.UsePlaces(PlaceTree(places))

	priya := DemoAccount{
		Name: "Priya Shah", Email: "priya@acme.example", Password: newPassword(),
		Access: "Administrator across the organisation",
	}
	s, err := people.Setup(ctx, idapi.SetupInput{Code: code, Name: priya.Name, Email: priya.Email, Password: priya.Password})
	if err != nil {
		return out, fmt.Errorf("demo: set up: %w", err)
	}
	admin := idapi.WithPrincipal(ctx, s.Principal)
	out.Accounts = append(out.Accounts, priya)

	tree, err := demoPlaces(ctx, places)
	if err != nil {
		return out, err
	}
	workplace, err := people.CreateRole(admin, idapi.RoleInput{
		Name: "Workplace admin", Description: "Runs the places and floor plans of a site.",
		Capabilities: []idapi.Capability{kernel.PlacesManage, kernel.PlansView, kernel.PlansEdit, kernel.PlansReview},
	})
	if err != nil {
		return out, fmt.Errorf("demo: role: %w", err)
	}
	reviewer, err := people.CreateRole(admin, idapi.RoleInput{
		Name: "Reviewer", Description: "Approves or sends back floor plans.",
		Capabilities: []idapi.Capability{kernel.PlansView, kernel.PlansReview},
	})
	if err != nil {
		return out, fmt.Errorf("demo: role: %w", err)
	}

	until := now.Add(expiresIn)
	type grant struct {
		role  string
		place kernel.Place
		until *time.Time
	}
	for _, p := range []struct {
		name, email, access string
		grants              []grant
	}{
		{
			"Raj Patel", "raj@acme.example", "Workplace admin at the London site",
			[]grant{{workplace.ID, tree["London"], nil}},
		},
		{
			"Mia Jones", "mia@acme.example", "Editor on London B1 floor L3 only",
			[]grant{{idapi.RoleEditor, tree["L3"], nil}},
		},
		{
			"Sam Okafor", "sam@acme.example", "Viewer at the Manchester site; Reviewer on London B1 floor G until " +
				until.UTC().Format("2006-01-02 15:04 MST"),
			[]grant{{idapi.RoleViewer, tree["Manchester"], nil}, {reviewer.ID, tree["G"], &until}},
		},
	} {
		a := DemoAccount{Name: p.name, Email: p.email, Password: newPassword(), Access: p.access}
		u, err := join(ctx, admin, people, a)
		if err != nil {
			return out, err
		}
		for _, g := range p.grants {
			if _, err := people.CreateAssignment(admin, idapi.AssignmentInput{
				PrincipalType: idapi.PrincipalUser, PrincipalID: u, RoleID: g.role, Scope: g.place, ValidUntil: g.until,
			}); err != nil {
				return out, fmt.Errorf("demo: assign %s to %s: %w", g.role, p.name, err)
			}
		}
		out.Accounts = append(out.Accounts, a)
	}
	return out, placePlans(ctx, places, tree, plans, out.Plans)
}

// demoPlaces makes London (building B1, floors G and L3) and Manchester
// (building M1, floor G), and returns them by name; London's ground floor
// is "G" and Manchester's "M1 G".
func demoPlaces(ctx context.Context, places DemoPlaces) (map[string]kernel.Place, error) {
	tree := map[string]kernel.Place{}
	for _, site := range []struct {
		name, tz, building string
		floors             []string
	}{
		{"London", "Europe/London", "B1", []string{"G", "L3"}},
		{"Manchester", "Europe/London", "M1", []string{"G"}},
	} {
		s, err := places.CreateSite(ctx, wpapi.SiteInput{Name: site.name, Timezone: site.tz})
		if err != nil {
			return nil, fmt.Errorf("demo: site %s: %w", site.name, err)
		}
		tree[site.name] = kernel.Place{Kind: kernel.PlaceSite, ID: s.ID}
		b, err := places.CreateBuilding(ctx, s.ID, wpapi.BuildingInput{Name: site.building})
		if err != nil {
			return nil, fmt.Errorf("demo: building %s: %w", site.building, err)
		}
		tree[site.building] = kernel.Place{Kind: kernel.PlaceBuilding, ID: b.ID}
		for _, name := range site.floors {
			f, err := places.CreateFloor(ctx, b.ID, wpapi.FloorInput{Name: name, Ordinal: map[string]int{"G": 0, "L3": 3}[name]})
			if err != nil {
				return nil, fmt.Errorf("demo: floor %s: %w", name, err)
			}
			key := name
			if site.name != "London" {
				key = site.building + " " + name
			}
			tree[key] = kernel.Place{Kind: kernel.PlaceFloor, ID: f.ID}
		}
	}
	return tree, nil
}

// placePlans puts plans on the floors: one named for a floor (the demo's
// drawings are london-l3, london-g and manchester-g) goes there, and the
// rest are shared across the floors in turn. The first on each floor is
// made current.
func placePlans(ctx context.Context, places DemoPlaces, tree map[string]kernel.Place, plans []string, out map[string][]string) error {
	floors := []struct{ key, prefix string }{{"L3", "london-l3"}, {"G", "london-g"}, {"M1 G", "manchester-g"}}
	turn := 0
	for _, id := range plans {
		name := ""
		for _, f := range floors {
			if strings.HasPrefix(id, f.prefix) {
				name = f.key
			}
		}
		if name == "" {
			name = floors[turn%len(floors)].key
			turn++
		}
		f, err := floorOf(ctx, places, tree[name].ID)
		if err != nil {
			return err
		}
		if _, err := places.AssignPlan(ctx, f.ID, f.Version, id, f.Current == ""); err != nil {
			return fmt.Errorf("demo: put %s on %s: %w", id, name, err)
		}
		out[name] = append(out[name], id)
	}
	return nil
}

func floorOf(ctx context.Context, places wpapi.Service, id string) (wpapi.Floor, error) {
	all, err := places.Places(ctx)
	if err != nil {
		return wpapi.Floor{}, fmt.Errorf("demo: places: %w", err)
	}
	for _, f := range all.Floors {
		if f.ID == id {
			return f, nil
		}
	}
	return wpapi.Floor{}, fmt.Errorf("demo: floor %s: %w", id, wpapi.ErrNotFound)
}

// join invites a person with no organisation-wide role and accepts for
// them, returning their id: everything they may do comes from the
// assignments made next.
func join(ctx, admin context.Context, people *identity.Module, a DemoAccount) (string, error) {
	u, code, err := people.Invite(admin, idapi.UserInput{Name: a.Name, Email: a.Email})
	if err != nil {
		return "", fmt.Errorf("demo: invite %s: %w", a.Name, err)
	}
	if _, err := people.Accept(ctx, idapi.AcceptInput{Code: code.Code, Password: a.Password}); err != nil {
		return "", fmt.Errorf("demo: accept for %s: %w", a.Name, err)
	}
	return u.ID, nil
}

// newPassword is a fresh one for each run, so a demo server left reachable
// doesn't share its passwords with every other.
func newPassword() string {
	var b [10]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	s := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
	return s[:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:]
}
