package authz_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var (
	now    = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	london = kernel.Place{Kind: kernel.PlaceSite, ID: "london"}
	b1     = kernel.Place{Kind: kernel.PlaceBuilding, ID: "b1"}
	l3     = kernel.Place{Kind: kernel.PlaceFloor, ID: "l3"}
	g      = kernel.Place{Kind: kernel.PlaceFloor, ID: "g"}
	manc   = kernel.Place{Kind: kernel.PlaceSite, ID: "manchester"}
	tree   = kernel.PlaceTree{Parent: map[kernel.Place]kernel.Place{
		london: kernel.Organisation, manc: kernel.Organisation, b1: london, l3: b1, g: b1,
	}}
	mia = kernel.Principal{ID: "usr_mia", Kind: kernel.KindUser}
)

func at(d time.Duration) *time.Time { t := now.Add(d); return &t }

func decide(t *testing.T, p kernel.Principal, c kernel.Capability, place kernel.Place) kernel.Decision {
	t.Helper()
	d, err := authz.Decide(p, c, place, tree, now)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestUnitCascade(t *testing.T) {
	p := mia
	p.Grants = []kernel.Grant{{ID: "asg_site", Capabilities: []kernel.Capability{kernel.PlansView}, Scope: london}}
	for place, want := range map[kernel.Place]bool{london: true, b1: true, l3: true, g: true, manc: false, kernel.Organisation: false} {
		d := decide(t, p, kernel.PlansView, place)
		if d.Allowed != want {
			t.Errorf("view at %s: %v", place, d.Allowed)
		}
		if want && !slices.Equal(d.Reasons, []string{"asg_site"}) {
			t.Errorf("reasons at %s: %v", place, d.Reasons)
		}
		if !want && len(d.Reasons) != 0 {
			t.Errorf("a refusal with reasons at %s: %v", place, d.Reasons)
		}
	}
	// The capability is what's granted: view isn't edit.
	if decide(t, p, kernel.PlansEdit, l3).Allowed {
		t.Fatal("edit from a view grant")
	}
	// A place the tree doesn't know is under the organisation only.
	if decide(t, p, kernel.PlansView, kernel.Place{Kind: kernel.PlaceFloor, ID: "unknown"}).Allowed {
		t.Fatal("unknown place reached from London")
	}
	org := mia
	org.Grants = []kernel.Grant{{ID: "asg_org", Capabilities: []kernel.Capability{kernel.PlansView}, Scope: kernel.Organisation}}
	if !decide(t, org, kernel.PlansView, kernel.Place{Kind: kernel.PlaceFloor, ID: "unknown"}).Allowed {
		t.Fatal("organisation grant misses an unknown place")
	}
}

func TestUnitDefaultDeny(t *testing.T) {
	if d := decide(t, mia, kernel.PlansView, kernel.Organisation); d.Allowed {
		t.Fatal("no grants, allowed")
	}
	// Someone else's grant isn't mine.
	other := kernel.Principal{ID: "usr_raj", Kind: kernel.KindUser}
	p := mia
	p.Grants = []kernel.Grant{{ID: "asg_x", Capabilities: []kernel.Capability{kernel.PlansView}, Scope: kernel.Organisation}}
	d, err := authz.Decide(other, kernel.PlansView, l3, tree, now)
	if err != nil || d.Allowed {
		t.Fatalf("other principal: %+v %v", d, err)
	}
	// An anonymous or unknown kind is still a principal, only never granted.
	if d := decide(t, kernel.Principal{Kind: "martian"}, kernel.PlansView, l3); d.Allowed {
		t.Fatal("unknown kind allowed")
	}
}

func TestUnitExpiry(t *testing.T) {
	cases := []struct {
		name        string
		from, until *time.Time
		want        bool
	}{
		{"undated", nil, nil, true},
		{"started", at(-time.Hour), nil, true},
		{"starts now", at(0), nil, true},
		{"not yet", at(time.Minute), nil, false},
		{"ends later", nil, at(time.Minute), true},
		{"ends now", nil, at(0), false},
		{"ended", nil, at(-time.Minute), false},
		{"within", at(-time.Hour), at(time.Hour), true},
		{"window ahead", at(time.Hour), at(2 * time.Hour), false},
		{"window past", at(-2 * time.Hour), at(-time.Hour), false},
	}
	for _, c := range cases {
		gr := kernel.Grant{ID: "asg_" + c.name, Capabilities: []kernel.Capability{kernel.PlansReview}, Scope: b1, From: c.from, Until: c.until}
		p := mia
		p.Grants = []kernel.Grant{gr}
		if got := decide(t, p, kernel.PlansReview, l3).Allowed; got != c.want {
			t.Errorf("%s: Cedar says %v", c.name, got)
		}
		if got := gr.Current(now); got != c.want {
			t.Errorf("%s: Current says %v", c.name, got)
		}
		if got := len(authz.Held(p.Grants, now)) > 0; got != c.want {
			t.Errorf("%s: Held says %v", c.name, got)
		}
	}
}

func TestUnitGroups(t *testing.T) {
	gr := kernel.Grant{ID: "asg_team", Capabilities: []kernel.Capability{kernel.PlansEdit}, Scope: manc, Group: "manchester-team"}
	p := mia
	p.Grants = []kernel.Grant{gr}
	if decide(t, p, kernel.PlansEdit, manc).Allowed {
		t.Fatal("not in the group, allowed")
	}
	if s := authz.Scopes(p, kernel.PlansEdit, tree, now); len(s.Places) != 0 {
		t.Fatalf("not in the group, scopes %v", s.Places)
	}
	p.Groups = []string{"other", "manchester-team"}
	if d := decide(t, p, kernel.PlansEdit, manc); !d.Allowed || !slices.Equal(d.Reasons, []string{"asg_team"}) {
		t.Fatalf("in the group: %+v", d)
	}
}

func TestUnitPolicyText(t *testing.T) {
	gr := kernel.Grant{ID: "asg_1", Role: "editor", Capabilities: []kernel.Capability{kernel.PlansEdit}, Scope: l3, Until: at(time.Hour)}
	if authz.Policy(mia, gr, kernel.PlansView) != nil {
		t.Fatal("a policy for a capability the grant lacks")
	}
	text := string(authz.Policies(kernel.Principal{ID: "usr_mia", Kind: kernel.KindUser, Grants: []kernel.Grant{gr}}, kernel.PlansEdit).MarshalCedar())
	for _, want := range []string{`@assignment("asg_1")`, `@role("editor")`, `Action::"plans.edit"`, `Floor::"l3"`, `User::"usr_mia"`, "context.now"} {
		if !strings.Contains(text, want) {
			t.Errorf("policy lacks %s:\n%s", want, text)
		}
	}
}

// TestUnitScopesAgreeWithDecide: the list filter (Scopes, Covers) and the
// per-request decision (Cedar) must never disagree, or a list would show
// what opening it refuses, or hide what it allows. Random trees, grants
// and times, every place and capability.
func TestUnitScopesAgreeWithDecide(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	caps := []kernel.Capability{kernel.PlansView, kernel.PlansEdit, kernel.PlansReview, kernel.PlacesManage}
	for round := range 200 {
		tr := kernel.PlaceTree{Parent: map[kernel.Place]kernel.Place{}}
		places := []kernel.Place{kernel.Organisation}
		for s := range 1 + r.IntN(3) {
			site := kernel.Place{Kind: kernel.PlaceSite, ID: fmt.Sprint("s", s)}
			tr.Parent[site] = kernel.Organisation
			places = append(places, site)
			for b := range r.IntN(3) {
				bl := kernel.Place{Kind: kernel.PlaceBuilding, ID: fmt.Sprint(site.ID, "b", b)}
				tr.Parent[bl] = site
				places = append(places, bl)
				for f := range r.IntN(3) {
					fl := kernel.Place{Kind: kernel.PlaceFloor, ID: fmt.Sprint(bl.ID, "f", f)}
					tr.Parent[fl] = bl
					places = append(places, fl)
				}
			}
		}
		p := kernel.Principal{ID: "usr_x", Kind: kernel.KindUser, Groups: []string{"in"}}
		for i := range r.IntN(5) {
			gr := kernel.Grant{ID: fmt.Sprint("asg_", i), Scope: places[r.IntN(len(places))]}
			for _, c := range caps {
				if r.IntN(2) == 0 {
					gr.Capabilities = append(gr.Capabilities, c)
				}
			}
			switch r.IntN(4) {
			case 1:
				gr.Until = at(time.Duration(r.IntN(7)-3) * time.Hour)
			case 2:
				gr.From = at(time.Duration(r.IntN(7)-3) * time.Hour)
			}
			switch r.IntN(4) {
			case 1:
				gr.Group = "in"
			case 2:
				gr.Group = "out"
			}
			p.Grants = append(p.Grants, gr)
		}
		for _, c := range caps {
			s := authz.Scopes(p, c, tr, now)
			for _, place := range places {
				d, err := authz.Decide(p, c, place, tr, now)
				if err != nil {
					t.Fatal(err)
				}
				if d.Allowed != s.Covers(place) {
					t.Fatalf("round %d: %s at %s: Cedar %v, Scopes %v\ngrants %+v", round, c, place, d.Allowed, s.Covers(place), p.Grants)
				}
				if d.Allowed && !slices.Contains(authz.Held(p.Grants, now), c) {
					t.Fatalf("round %d: allowed %s, which Held lacks", round, c)
				}
			}
		}
	}
}
