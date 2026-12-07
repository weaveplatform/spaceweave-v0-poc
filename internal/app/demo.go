package app

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

// DemoAccount is one person or token the demo made, and how it signs in.
type DemoAccount struct {
	Name, Email, Password, Access string
	// Token is an application token's secret, for one that is a token.
	Token string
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

// subtree is the resource patterns of everything under a place, of every
// service: the place itself and what its path leads to.
func subtree(t kernel.PlaceTree, p kernel.Place) []string {
	_, _, res, _ := t.PlaceSRN(p).Parts()
	return []string{"srn:spaceweave:*::" + res, "srn:spaceweave:*::" + res + "/*"}
}

func statement(sid string, effect kernel.Effect, actions, resources []string) kernel.Statement {
	return kernel.Statement{Sid: sid, Effect: effect, Action: actions, Resource: resources}
}

func document(s ...kernel.Statement) string {
	b, _ := json.MarshalIndent(kernel.Document{Version: kernel.PolicyVersion, Statement: s}, "", "  ")
	return string(b)
}

// SeedDemo fills a fresh server with an organisation to try IAM-style
// policies on: two sites, a building on each, three floors, four people
// and an application token, each allowed different things in a different
// way. plans are floor plans already in the catalogue, put on the floors
// so each person sees some and not others. expiresIn is how long Mia's
// review statement lasts.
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

	sam := DemoAccount{
		Name: "Sam Okafor", Email: "sam@acme.example", Password: newPassword(),
		Access: "Organisation admin: the administrator group, which has AdministratorAccess",
	}
	s, err := people.Setup(ctx, idapi.SetupInput{Code: code, Name: sam.Name, Email: sam.Email, Password: sam.Password})
	if err != nil {
		return out, fmt.Errorf("demo: set up: %w", err)
	}
	admin := idapi.WithPrincipal(ctx, s.Principal)
	out.Accounts = append(out.Accounts, sam)

	ids, err := demoPlaces(ctx, places)
	if err != nil {
		return out, err
	}
	all, err := places.Places(ctx)
	if err != nil {
		return out, fmt.Errorf("demo: places: %w", err)
	}
	tree := all.Kernel()
	if err := seedPolicies(admin, people, tree, ids); err != nil {
		return out, err
	}
	until := now.Add(expiresIn).UTC().Truncate(time.Second)
	accounts, err := seedPeople(ctx, admin, people, tree, ids, until)
	if err != nil {
		return out, err
	}
	out.Accounts = append(out.Accounts, accounts...)
	kiosk, err := seedToken(admin, people)
	if err != nil {
		return out, err
	}
	out.Accounts = append(out.Accounts, kiosk)
	return out, placePlans(ctx, places, ids, plans, out.Plans)
}

// step is one named change of the demo seed.
type step struct {
	what string
	do   func() error
}

// steps runs each in turn, stopping at the first that fails.
func steps(all ...step) error {
	for _, st := range all {
		if err := st.do(); err != nil {
			return fmt.Errorf("demo: %s: %w", st.what, err)
		}
	}
	return nil
}

// ignore drops a result the seed doesn't need.
func ignore[T any](_ T, err error) error { return err }

// denyPlanDeletion is the demo's guardrail. Like an SCP, a guardrail must
// allow an action before anyone may take it, so it starts by allowing
// everything; then only administrators may delete plans.
const denyPlanDeletion = `{
  "Version": "` + kernel.PolicyVersion + `",
  "Statement": [
    {"Sid": "AllowEverythingElse", "Effect": "Allow", "Action": "*", "Resource": "*"},
    {
      "Sid": "OnlyAdministratorsDelete",
      "Effect": "Deny",
      "Action": "floorplans:DeleteFloorPlan",
      "Resource": "*",
      "Condition": {"ForAllValues:StringNotEquals": {"sw:PrincipalGroups": ["administrator"]}}
    }
  ]
}`

// seedPolicies makes the London facilities group and its policy, and the
// guardrail that keeps floor plans from being deleted.
func seedPolicies(admin context.Context, people *identity.Module, tree kernel.PlaceTree, ids map[string]kernel.Place) error {
	var group idapi.Role
	return steps(
		step{"group", func() (err error) {
			group, err = people.CreateRole(admin, idapi.RoleInput{
				Name: "london-facilities", Description: "Runs London's places and floor plans.", Capabilities: []idapi.Capability{},
			})
			return err //nolint:wrapcheck // steps names it
		}},
		step{"policy", func() error {
			return ignore(people.CreatePolicy(admin, idapi.PolicyInput{
				Name: "LondonFacilitiesAccess", Description: "Everything on places and floor plans in the London site.",
				Kind: kernel.KindIdentity, Document: document(
					statement("LondonPlacesAndPlans", kernel.Allow, []string{"places:*", "floorplans:*"}, subtree(tree, ids["London"])),
					statement("SeeTheOrganisation", kernel.Allow, []string{"places:GetOrganisation"}, []string{string(kernel.OrganisationSRN)}),
				),
			}))
		}},
		step{"attach", func() error {
			return people.AttachPolicy(admin, idapi.PrincipalRef{Type: idapi.PrincipalGroup, ID: group.ID}, "LondonFacilitiesAccess") //nolint:wrapcheck // steps names it
		}},
		step{"guardrail", func() error {
			return ignore(people.CreatePolicy(admin, idapi.PolicyInput{
				Name: "DenyPlanDeletion", Description: "Only administrators delete floor plans.", Kind: kernel.KindGuardrail,
				Document: denyPlanDeletion,
			}))
		}},
		step{"attach guardrail", func() error {
			return ignore(people.AttachGuardrail(admin, "DenyPlanDeletion", kernel.OrganisationSRN))
		}},
	)
}

// seedPeople invites Priya, Raj and Mia, and gives each their access.
func seedPeople(
	ctx, admin context.Context, people *identity.Module, tree kernel.PlaceTree, ids map[string]kernel.Place, until time.Time,
) ([]DemoAccount, error) {
	editPlans := []string{
		"floorplans:Get*", "floorplans:List*", "floorplans:UpdateFloorPlan", "floorplans:RetraceFloorPlan",
		"floorplans:ApproveFloorPlan", "floorplans:RejectFloorPlan", "places:Get*", "places:List*",
	}
	review := statement("ReviewGroundFloor", kernel.Allow, []string{"floorplans:ApproveFloorPlan", "floorplans:RejectFloorPlan"},
		subtree(tree, ids["M1 G"]))
	review.Condition = map[string]kernel.Conditions{"DateLessThan": {"sw:CurrentTime": {until.Format(time.RFC3339)}}}
	type inline struct{ name, doc string }
	var out []DemoAccount
	for _, p := range []struct {
		name, email, access, group string
		inline                     *inline
	}{
		{
			"Priya Shah", "priya@acme.example",
			"Member of london-facilities, whose LondonFacilitiesAccess policy allows places:* and floorplans:* on London", "london-facilities", nil,
		},
		{
			"Raj Patel", "raj@acme.example", "Inline policy EditFloorL3: floor plan edits on London B1 floor L3 only", "",
			&inline{"EditFloorL3", document(statement("EditL3", kernel.Allow, editPlans, subtree(tree, ids["L3"])))},
		},
		{
			"Mia Jones", "mia@acme.example", "Inline policy: read-only on Manchester; may approve or reject on Manchester M1 floor G until " +
				until.Format("2006-01-02 15:04 MST"), "",
			&inline{"ManchesterReviewer", document(
				statement("ReadManchester", kernel.Allow, []string{"*:Get*", "*:List*"}, subtree(tree, ids["Manchester"])),
				review)},
		},
	} {
		a := DemoAccount{Name: p.name, Email: p.email, Password: newPassword(), Access: p.access}
		u, err := join(ctx, admin, people, a)
		if err != nil {
			return nil, err
		}
		if p.group != "" {
			if err := addToGroup(admin, people, u, p.group); err != nil {
				return nil, err
			}
		}
		if p.inline != nil {
			if _, err := people.PutInlinePolicy(admin, idapi.PrincipalRef{Type: idapi.PrincipalUser, ID: u},
				p.inline.name, p.inline.doc); err != nil {
				return nil, fmt.Errorf("demo: inline policy for %s: %w", p.name, err)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func addToGroup(admin context.Context, people *identity.Module, userID, groupName string) error {
	groups, err := people.Roles(admin)
	if err != nil {
		return fmt.Errorf("demo: groups: %w", err)
	}
	for _, g := range groups {
		if g.Name == groupName {
			u, err := people.User(admin, userID)
			if err != nil {
				return fmt.Errorf("demo: %w", err)
			}
			roles := append(slices.Clone(u.Roles), g.ID)
			_, err = people.UpdateUser(admin, userID, u.Version, idapi.UserUpdate{Roles: &roles})
			return err //nolint:wrapcheck // the module names it
		}
	}
	return fmt.Errorf("demo: no group %s: %w", groupName, idapi.ErrNotFound)
}

// seedToken makes the kiosk: an application token with
// FloorPlansFullAccess attached, held to reading by a ReadOnlyAccess
// boundary.
func seedToken(admin context.Context, people *identity.Module) (DemoAccount, error) {
	var t idapi.Issued
	ref := func() idapi.PrincipalRef { return idapi.PrincipalRef{Type: idapi.PrincipalToken, ID: t.Token.ID} }
	err := steps(
		step{"token", func() (err error) {
			t, err = people.CreateApplicationToken(admin, idapi.TokenInput{Name: "lobby-kiosk"})
			return err //nolint:wrapcheck // steps names it
		}},
		step{"token policy", func() error { return people.AttachPolicy(admin, ref(), "FloorPlansFullAccess") }}, //nolint:wrapcheck // steps names it
		step{"token boundary", func() error { return people.PutBoundary(admin, ref(), "ReadOnlyAccess") }},      //nolint:wrapcheck // steps names it
	)
	return DemoAccount{
		Name: "lobby-kiosk", Token: t.Secret,
		Access: "Application token: FloorPlansFullAccess attached, ReadOnlyAccess as its permissions boundary, so it only reads",
	}, err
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

// join invites a person in no group and accepts for them, returning their
// id: everything they may do comes from the policies given next.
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
