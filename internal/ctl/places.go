package ctl

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	opclient "github.com/weaveplatform/spaceweave/pkg/client/operator"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// placeFlags are the fields of a site, building, floor or organisation.
// An update starts from the record as it is and changes only the flags
// given, so renaming a site doesn't clear its address.
type placeFlags struct {
	name, region, address, timezone string
	latitude, longitude             float64
	ordinal                         int
	basedOn                         int
	current                         bool
}

func (f *placeFlags) based(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().IntVar(&f.basedOn, "based-on", 0,
		"the record version the change was made against (default: its current version)")
	return cmd
}

func (f *placeFlags) site(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().StringVar(&f.name, "name", "", "the site's name")
	cmd.Flags().StringVar(&f.timezone, "timezone", "", "IANA timezone, e.g. Europe/London")
	cmd.Flags().StringVar(&f.address, "address", "", "postal address, one line")
	cmd.Flags().Float64Var(&f.latitude, "latitude", 0, "latitude in degrees (with --longitude)")
	cmd.Flags().Float64Var(&f.longitude, "longitude", 0, "longitude in degrees (with --latitude)")
	return cmd
}

func (f *placeFlags) floor(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().StringVar(&f.name, "name", "", "the floor's name")
	cmd.Flags().IntVar(&f.ordinal, "ordinal", 0, "the floor's order in the building: 0 is ground, negative is below")
	return cmd
}

func (f *placeFlags) named(cmd *cobra.Command, what string) *cobra.Command {
	cmd.Flags().StringVar(&f.name, "name", "", what)
	return cmd
}

// siteInput is in with the given flags applied.
func (f *placeFlags) siteInput(cmd *cobra.Command, in opclient.SiteInput) opclient.SiteInput {
	set := cmd.Flags().Changed
	if set("name") {
		in.Name = f.name
	}
	if set("timezone") {
		in.Timezone = f.timezone
	}
	if set("address") {
		in.Address = optional(f.address)
	}
	if set("latitude") {
		in.Latitude = &f.latitude
	}
	if set("longitude") {
		in.Longitude = &f.longitude
	}
	return in
}

func (f *placeFlags) floorInput(cmd *cobra.Command, in opclient.FloorInput) opclient.FloorInput {
	if cmd.Flags().Changed("name") {
		in.Name = f.name
	}
	if cmd.Flags().Changed("ordinal") {
		in.Ordinal = f.ordinal
	}
	return in
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// version is the record's version, or --based-on when given.
func (f *placeFlags) version(v int) int {
	if f.basedOn != 0 {
		return f.basedOn
	}
	return v
}

func places(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "places", Short: "Read the organisation's sites, buildings and floors"}
	root.AddCommand(
		remote("get", "Read the places as people browsing plans see them", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				r, err := c.API.GetPlacesWithResponse(cmd.Context())
				if err != nil {
					return nil, fmt.Errorf("read places: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
		remote("list", "Read every place with every floor's plans and versions (operator)", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				return operatorPlaces(cmd.Context(), c)
			}),
	)
	return root
}

func organisation(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "organisation", Short: "Change the organisation that owns the sites (operator)"}
	var f placeFlags
	set := remote("set", "Rename the organisation or change its region", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			p, err := operatorPlaces(cmd.Context(), c)
			if err != nil {
				return nil, err
			}
			in := opclient.OrganisationInput{Name: p.Organisation.Name, Region: p.Organisation.Region}
			if cmd.Flags().Changed("name") {
				in.Name = f.name
			}
			if cmd.Flags().Changed("region") {
				in.Region = optional(f.region)
			}
			r, err := c.Operator.UpdateOrganisationWithResponse(cmd.Context(),
				&opclient.UpdateOrganisationParams{BasedOn: f.version(p.Organisation.Version)}, in)
			if err != nil {
				return nil, fmt.Errorf("update organisation: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})
	f.named(set, "the organisation's name")
	set.Flags().StringVar(&f.region, "region", "", "where its data is kept, e.g. eu-west")
	root.AddCommand(f.based(set))
	return root
}

func sites(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "sites", Short: "Create, change and delete sites (operator)"}
	var f placeFlags
	create := f.site(remote("create", "Add a site", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			r, err := c.Operator.CreateSiteWithResponse(cmd.Context(), f.siteInput(cmd, opclient.SiteInput{}))
			if err != nil {
				return nil, fmt.Errorf("create site: %w", err)
			}
			return r.JSON201, checked(r.HTTPResponse, r.Body)
		}))
	update := f.based(f.site(remote("update ID", "Change a site; flags not given keep their values", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			s, err := findSite(cmd.Context(), c, args[0])
			if err != nil {
				return nil, err
			}
			in := opclient.SiteInput{Name: s.Name, Timezone: s.Timezone, Address: s.Address, Latitude: s.Latitude, Longitude: s.Longitude}
			r, err := c.Operator.UpdateSiteWithResponse(cmd.Context(), s.Id,
				&opclient.UpdateSiteParams{BasedOn: f.version(s.Version)}, f.siteInput(cmd, in))
			if err != nil {
				return nil, fmt.Errorf("update site: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})))
	del := f.based(remote("delete ID", "Delete a site with no buildings", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			s, err := findSite(cmd.Context(), c, args[0])
			if err != nil {
				return nil, err
			}
			r, err := c.Operator.DeleteSiteWithResponse(cmd.Context(), s.Id, &opclient.DeleteSiteParams{BasedOn: f.version(s.Version)})
			if err != nil {
				return nil, fmt.Errorf("delete site: %w", err)
			}
			return deleted(s.Id), checked(r.HTTPResponse, r.Body)
		}))
	root.AddCommand(create, update, del)
	return root
}

func buildings(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "buildings", Short: "Create, rename and delete buildings (operator)"}
	var f placeFlags
	create := f.named(remote("create SITE_ID", "Add a building to a site", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			r, err := c.Operator.CreateBuildingWithResponse(cmd.Context(), args[0], opclient.BuildingInput{Name: f.name})
			if err != nil {
				return nil, fmt.Errorf("create building: %w", err)
			}
			return r.JSON201, checked(r.HTTPResponse, r.Body)
		}), "the building's name")
	update := f.based(f.named(remote("update ID", "Rename a building", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			b, err := findBuilding(cmd.Context(), c, args[0])
			if err != nil {
				return nil, err
			}
			r, err := c.Operator.UpdateBuildingWithResponse(cmd.Context(), b.Id,
				&opclient.UpdateBuildingParams{BasedOn: f.version(b.Version)}, opclient.BuildingInput{Name: f.name})
			if err != nil {
				return nil, fmt.Errorf("update building: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		}), "the building's new name"))
	del := f.based(remote("delete ID", "Delete a building with no floors", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			b, err := findBuilding(cmd.Context(), c, args[0])
			if err != nil {
				return nil, err
			}
			r, err := c.Operator.DeleteBuildingWithResponse(cmd.Context(), b.Id, &opclient.DeleteBuildingParams{BasedOn: f.version(b.Version)})
			if err != nil {
				return nil, fmt.Errorf("delete building: %w", err)
			}
			return deleted(b.Id), checked(r.HTTPResponse, r.Body)
		}))
	root.AddCommand(create, update, del)
	return root
}

func floors(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "floors", Short: "Create, change and delete floors, and put floor plans on them (operator)"}
	var f placeFlags
	floor := func(use, short string, nargs int, run func(*cobra.Command, *sdk.Client, opclient.Floor, []string) (any, error)) *cobra.Command {
		return f.based(remote(use, short, nargs, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				fl, err := findFloor(cmd.Context(), c, args[0])
				if err != nil {
					return nil, err
				}
				return run(cmd, c, fl, args)
			}))
	}
	create := f.floor(remote("create BUILDING_ID", "Add a floor to a building", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			r, err := c.Operator.CreateFloorWithResponse(cmd.Context(), args[0], f.floorInput(cmd, opclient.FloorInput{}))
			if err != nil {
				return nil, fmt.Errorf("create floor: %w", err)
			}
			return r.JSON201, checked(r.HTTPResponse, r.Body)
		}))
	update := f.floor(floor("update ID", "Rename or renumber a floor; flags not given keep their values", 1,
		func(cmd *cobra.Command, c *sdk.Client, fl opclient.Floor, _ []string) (any, error) {
			in := f.floorInput(cmd, opclient.FloorInput{Name: fl.Name, Ordinal: fl.Ordinal})
			r, err := c.Operator.UpdateFloorWithResponse(cmd.Context(), fl.Id, &opclient.UpdateFloorParams{BasedOn: f.version(fl.Version)}, in)
			if err != nil {
				return nil, fmt.Errorf("update floor: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		}))
	del := floor("delete ID", "Delete a floor with no floor plans", 1,
		func(cmd *cobra.Command, c *sdk.Client, fl opclient.Floor, _ []string) (any, error) {
			r, err := c.Operator.DeleteFloorWithResponse(cmd.Context(), fl.Id, &opclient.DeleteFloorParams{BasedOn: f.version(fl.Version)})
			if err != nil {
				return nil, fmt.Errorf("delete floor: %w", err)
			}
			return deleted(fl.Id), checked(r.HTTPResponse, r.Body)
		})
	assign := floor("assign ID PLAN_ID", "Put a floor plan on the floor; --current makes it the plan people see", 2,
		func(cmd *cobra.Command, c *sdk.Client, fl opclient.Floor, args []string) (any, error) {
			current := f.current
			r, err := c.Operator.AssignFloorPlanWithResponse(cmd.Context(), fl.Id, args[1],
				&opclient.AssignFloorPlanParams{BasedOn: f.version(fl.Version), Current: &current})
			if err != nil {
				return nil, fmt.Errorf("assign floor plan: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})
	assign.Flags().BoolVar(&f.current, "current", false, "make it the floor's current plan (it must be approved)")
	unassign := floor("unassign ID PLAN_ID", "Take a floor plan off the floor; the plan is kept", 2,
		func(cmd *cobra.Command, c *sdk.Client, fl opclient.Floor, args []string) (any, error) {
			r, err := c.Operator.UnassignFloorPlanWithResponse(cmd.Context(), fl.Id, args[1],
				&opclient.UnassignFloorPlanParams{BasedOn: f.version(fl.Version)})
			if err != nil {
				return nil, fmt.Errorf("unassign floor plan: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})
	root.AddCommand(create, update, del, assign, unassign)
	return root
}

func deleted(id string) map[string]any { return map[string]any{"deleted": id} }

// operatorPlaces is every place with every floor's plans; each record's
// version is the basedOn a change to it names.
func operatorPlaces(ctx context.Context, c *sdk.Client) (*opclient.Places, error) {
	r, err := c.Operator.GetOperatorPlacesWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("read places: %w", err)
	}
	return r.JSON200, checked(r.HTTPResponse, r.Body)
}

func findSite(ctx context.Context, c *sdk.Client, id string) (opclient.Site, error) {
	p, err := operatorPlaces(ctx, c)
	if err != nil {
		return opclient.Site{}, err
	}
	for _, s := range p.Sites {
		if s.Id == id {
			return s, nil
		}
	}
	return opclient.Site{}, fmt.Errorf("%w: there is no site %s", ErrUsage, id)
}

func findBuilding(ctx context.Context, c *sdk.Client, id string) (opclient.Building, error) {
	p, err := operatorPlaces(ctx, c)
	if err != nil {
		return opclient.Building{}, err
	}
	for _, s := range p.Sites {
		for _, b := range deref(s.Buildings) {
			if b.Id == id {
				return b, nil
			}
		}
	}
	return opclient.Building{}, fmt.Errorf("%w: there is no building %s", ErrUsage, id)
}

func findFloor(ctx context.Context, c *sdk.Client, id string) (opclient.Floor, error) {
	p, err := operatorPlaces(ctx, c)
	if err != nil {
		return opclient.Floor{}, err
	}
	for _, s := range p.Sites {
		for _, b := range deref(s.Buildings) {
			for _, f := range deref(b.Floors) {
				if f.Id == id {
					return f, nil
				}
			}
		}
	}
	return opclient.Floor{}, fmt.Errorf("%w: there is no floor %s", ErrUsage, id)
}

func deref[T any](p *[]T) []T {
	if p == nil {
		return nil
	}
	return *p
}
