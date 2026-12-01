package acceptance

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/cucumber/godog"
)

func workplaceSteps(sc *godog.ScenarioContext, world func() *featureWorld) {
	sc.Step(`^the remote CLI creates the site "([^"]+)" with the building "([^"]+)" and the floor "([^"]+)"$`,
		func(site, building, floor string) error { return world().layOut(site, building, floor) })
	sc.Step(`^the remote CLI puts the floorplan on "([^"]+)"$`, func(floor string) error {
		return world().place("floors", "assign", world().places[floor], world().id)
	})
	sc.Step(`^the remote CLI makes the floorplan current on "([^"]+)"$`, func(floor string) error {
		return world().place("floors", "assign", world().places[floor], world().id, "--current")
	})
	sc.Step(`^the remote CLI deletes the (building|floor) "([^"]+)"$`, func(kind, name string) error {
		return world().place(kind+"s", "delete", world().places[name])
	})
	sc.Step(`^the remote CLI renames the site "([^"]+)" to "([^"]+)" as of version (\d+)$`, func(site, name string, version int) error {
		return world().place("sites", "update", world().places[site], "--name", name, "--based-on", strconv.Itoa(version))
	})
	sc.Step(`^the CLI succeeds$`, func() error {
		if world().cliCode != 0 {
			return fmt.Errorf("CLI exit %d: %s", world().cliCode, world().cliError)
		}
		return nil
	})
	sc.Step(`^people browsing see "([^"]+)" with no current plan$`, func(floor string) error {
		return world().browse(floor, "")
	})
	sc.Step(`^people browsing see "([^"]+)" showing the floorplan$`, func(floor string) error {
		return world().browse(floor, world().id)
	})
}

// layOut creates a site, building and floor, remembering their ids by name.
func (w *featureWorld) layOut(site, building, floor string) error {
	w.places = map[string]string{}
	for _, step := range []struct {
		name string
		args []string
	}{
		{site, []string{"sites", "create", "--name", site, "--timezone", "Europe/London"}},
		{building, []string{"buildings", "create", "", "--name", building}},
		{floor, []string{"floors", "create", "", "--name", floor, "--ordinal", "1"}},
	} {
		if step.args[2] == "" {
			step.args[2] = w.places[map[string]string{"buildings": site, "floors": building}[step.args[0]]]
		}
		out, err := w.cli(step.args...)
		if err != nil {
			return err
		}
		var created struct{ ID string }
		if err := json.Unmarshal(out, &created); err != nil || created.ID == "" {
			return fmt.Errorf("decode %v: %s", step.args, out)
		}
		w.places[step.name] = created.ID
	}
	return nil
}

// place runs a CLI command that may fail, keeping its exit for later steps.
func (w *featureWorld) place(args ...string) error {
	_, w.cliError, w.cliCode = control(w.t, w.server.base, featureProductToken, featureOperatorToken, args...)
	return nil
}

// browse checks what /places shows people on a floor.
func (w *featureWorld) browse(floor, current string) error {
	out, err := w.cli("places", "get")
	if err != nil {
		return err
	}
	var p struct {
		Sites []struct {
			Buildings []struct {
				Floors []struct {
					ID, Name, Current string
					Plans             []struct{ ID string }
				}
			}
		}
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return fmt.Errorf("decode places: %w", err)
	}
	for _, s := range p.Sites {
		for _, b := range s.Buildings {
			for _, f := range b.Floors {
				if f.Name != floor {
					continue
				}
				if f.Current != current || (current == "" && len(f.Plans) != 0) {
					return fmt.Errorf("%s shows %q, want %q: %s", floor, f.Current, current, out)
				}
				return nil
			}
		}
	}
	return fmt.Errorf("no floor %s: %s", floor, out)
}
