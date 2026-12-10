package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/dashboard"
	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	planapi "github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

type dashboardPlaces wpapi.Places

func (p dashboardPlaces) Places(context.Context) (wpapi.Places, error) {
	return wpapi.Places(p), nil
}

type dashboardPlans []planapi.Entry

func (p dashboardPlans) List() ([]planapi.Entry, error) { return p, nil }

type dashboardGrant func(kernel.Action, kernel.SRN) bool

func (g dashboardGrant) Authorize(_ context.Context, action kernel.Action, srn kernel.SRN) (kernel.Decision, error) {
	if g(action, srn) {
		return kernel.Decision{Outcome: kernel.Allowed}, nil
	}
	return kernel.Decision{Outcome: kernel.ImplicitDeny}, nil
}

func (dashboardGrant) Places(context.Context) (kernel.PlaceTree, error) {
	return kernel.PlaceTree{}, nil
}

func dashboardFixture(t *testing.T) (dashboardWorkplace, *dashboard.Service, wpapi.Places) {
	t.Helper()
	places := wpapi.Places{
		Sites: []wpapi.Site{
			{ID: "north", SiteInput: wpapi.SiteInput{Name: "North"}},
			{ID: "south", SiteInput: wpapi.SiteInput{Name: "South"}},
		},
		Buildings: []wpapi.Building{
			{ID: "n1", SiteID: "north", BuildingInput: wpapi.BuildingInput{Name: "North One"}},
			{ID: "s1", SiteID: "south", BuildingInput: wpapi.BuildingInput{Name: "South One"}},
		},
		Floors: []wpapi.Floor{
			{ID: "floor-n1", BuildingID: "n1", FloorInput: wpapi.FloorInput{Name: "Level One"},
				Current: "p-approved", Plans: []wpapi.PlanRef{{ID: "p-approved"}, {ID: "p-draft"}, {ID: "p-failed"}, {ID: "p-working"}}},
			{ID: "floor-n2", BuildingID: "n1", FloorInput: wpapi.FloorInput{Name: "Level Two"}},
			{ID: "floor-s1", BuildingID: "s1", FloorInput: wpapi.FloorInput{Name: "Level One"}, Current: "p-hidden"},
		},
	}
	work := dashboardWorkplace{
		places: dashboardPlaces(places),
		plans: dashboardPlans{
			{ID: "p-approved", Title: "North Approved", Status: planapi.Approved},
			{ID: "p-approved", Title: "North Approved", Status: planapi.Approved},
			{ID: "p-draft", Title: "North Draft", Status: planapi.Draft},
			{ID: "p-failed", Title: "North Failed", Status: planapi.Failed},
			{ID: "p-working", Title: "North Working", Status: planapi.Tracing},
			{ID: "p-hidden", Title: "South Hidden", Status: planapi.Draft},
			{ID: "p-unassigned", Title: "Unassigned", Status: planapi.Approved},
		},
	}
	service, err := dashboard.New(work.sites, work.cards())
	if err != nil {
		t.Fatal(err)
	}
	return work, service, places
}

func dashboardAppContext(t *testing.T, grant dashboardGrant) context.Context {
	t.Helper()
	ctx := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "person", Kind: kernel.KindUser})
	return kernel.WithAuthorizer(ctx, grant)
}

func dashboardCounts(snapshot dashapi.Snapshot) map[dashapi.CardID]map[dashapi.BucketID]int {
	cards := map[dashapi.CardID]map[dashapi.BucketID]int{}
	for _, card := range snapshot.Cards {
		cards[card.ID] = map[dashapi.BucketID]int{}
		for _, bucket := range card.Buckets {
			cards[card.ID][bucket.ID] = bucket.Count
		}
	}
	return cards
}

func TestUnitDashboardWorkplaceCoverage(t *testing.T) {
	work, service, places := dashboardFixture(t)
	tree := places.Kernel()
	floor := tree.PlaceSRN(kernel.Place{Kind: kernel.PlaceFloor, ID: "floor-n1"})
	ctx := work.bind(dashboardAppContext(t, func(action kernel.Action, srn kernel.SRN) bool {
		return srn == floor && (action == kernel.GetFloor || action == kernel.ListFloors || action == kernel.UpdateFloor)
	}))
	visible, err := places.Visible(ctx, nil)
	if err != nil || len(visible.Sites) != 1 || len(visible.Buildings) != 1 {
		t.Fatalf("expected structural ancestors in owning API: %+v, %v", visible, err)
	}
	snapshot, err := service.Snapshot(ctx, dashapi.Scope{})
	if err != nil || len(snapshot.Sites) != 0 {
		t.Fatalf("the structural site must not be a site choice: %+v, %v", snapshot, err)
	}
	buckets := dashboardCounts(snapshot)[dashapi.WorkplaceCoverage]
	if len(buckets) != 1 || buckets[dashboardFloors] != 1 {
		t.Fatalf("expected only the one managed floor: %v", buckets)
	}
	request := dashapi.PageRequest{Card: dashapi.WorkplaceCoverage, Bucket: dashboardFloors, Limit: 1}
	page, err := service.Items(ctx, request)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "floor-n1" || page.NextCursor != "" {
		t.Fatalf("floor drill-down: %+v, %v", page, err)
	}
	request.Scope.SiteID = "north"
	if _, err := service.Items(ctx, request); !errors.Is(err, dashapi.ErrSite) {
		t.Fatalf("a structural ancestor cannot be selected: %v", err)
	}

	admin := dashboardAppContext(t, func(kernel.Action, kernel.SRN) bool { return true })
	snapshot, err = service.Snapshot(work.bind(admin), dashapi.Scope{SiteID: "north"})
	if err != nil || len(snapshot.Sites) != 2 {
		t.Fatalf("expected two actual site choices: %+v, %v", snapshot, err)
	}
	counts := dashboardCounts(snapshot)
	if counts[dashapi.WorkplaceCoverage][dashboardFloors] != 2 || counts[dashapi.FloorPlanStatus][dashboardApproved] != 1 {
		t.Fatalf("wrong scoped floor or deduplicated plan count: %v", counts)
	}
	for _, card := range snapshot.Cards {
		for _, bucket := range card.Buckets {
			request := dashapi.PageRequest{Scope: snapshot.Scope, Card: card.ID, Bucket: bucket.ID, Limit: 1}
			count := 0
			for {
				page, err := service.Items(work.bind(admin), request)
				if err != nil {
					t.Fatal(err)
				}
				count += len(page.Items)
				if page.NextCursor == "" {
					break
				}
				request.Cursor = page.NextCursor
			}
			if count != bucket.Count {
				t.Fatalf("%s/%s counted %d rows and returned %d", card.ID, bucket.ID, bucket.Count, count)
			}
		}
	}
}

func TestUnitDashboardPlanResponsibilities(t *testing.T) {
	work, service, places := dashboardFixture(t)
	tree := places.Kernel()
	reviewPlan, failedPlan := tree.PlanSRN("p-draft"), tree.PlanSRN("p-failed")
	floor := tree.PlaceSRN(kernel.Place{Kind: kernel.PlaceFloor, ID: "floor-n2"})
	cases := []struct {
		name   string
		grant  dashboardGrant
		bucket dashapi.BucketID
		want   string
	}{
		{"view only", func(a kernel.Action, _ kernel.SRN) bool {
			return a == kernel.GetFloorPlan || a == kernel.ListFloorPlans || a == kernel.ListSites
		}, "", ""},
		{"reviewer", func(a kernel.Action, srn kernel.SRN) bool {
			return (a == kernel.GetFloorPlan || a == kernel.ApproveFloorPlan) && srn == reviewPlan
		}, dashboardPlanReview, "p-draft"},
		{"retrace", func(a kernel.Action, srn kernel.SRN) bool {
			return (a == kernel.GetFloorPlan || a == kernel.RetraceFloorPlan) && srn == failedPlan
		}, dashboardPlanRetrace, "p-failed"},
		{"assignment", func(a kernel.Action, srn kernel.SRN) bool {
			return (a == kernel.GetFloor || a == kernel.AssignFloorPlan) && srn == floor
		}, dashboardFloorAssign, "floor-n2"},
		{"installation with a hidden placement", func(a kernel.Action, srn kernel.SRN) bool {
			hidden := kernel.SRN("srn:spaceweave:floorplans::site/south/building/s1/floor/floor-s1/plan/p-hidden")
			return (a == kernel.GetFloorPlan || a == kernel.UpdateFloorPlan) && srn != hidden
		}, dashboardPlanUnassigned, "p-unassigned"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := work.bind(dashboardAppContext(t, tc.grant))
			snapshot, err := service.Snapshot(ctx, dashapi.Scope{})
			if err != nil {
				t.Fatal(err)
			}
			counts := dashboardCounts(snapshot)
			if tc.want == "" {
				if len(counts) != 0 {
					t.Fatalf("read-only plan access received management cards: %v", counts)
				}
				return
			}
			if attention := counts[dashapi.NeedsAttention]; len(attention) != 1 || attention[tc.bucket] != 1 {
				t.Fatalf("expected only the actionable bucket: %v", attention)
			}
			page, err := service.Items(ctx, dashapi.PageRequest{Card: dashapi.NeedsAttention, Bucket: tc.bucket})
			if err != nil || !slices.EqualFunc(page.Items, []string{tc.want}, func(item dashapi.Item, id string) bool { return item.ID == id }) {
				t.Fatalf("attention drill-down: %+v, %v", page, err)
			}
		})
	}
}

type unavailableDashboardPlaces struct{}

var errDashboardFixtureSource = errors.New("dashboard fixture source unavailable")

func (unavailableDashboardPlaces) Places(context.Context) (wpapi.Places, error) {
	return wpapi.Places{}, errDashboardFixtureSource
}

type unavailableDashboardPlans struct{}

func (unavailableDashboardPlans) List() ([]planapi.Entry, error) {
	return nil, errDashboardFixtureSource
}

func TestUnitDashboardSourceOutagesKeepIndependentCards(t *testing.T) {
	for _, source := range []string{"places", "plans"} {
		t.Run(source, func(t *testing.T) {
			work, _, _ := dashboardFixture(t)
			if source == "places" {
				work.places = unavailableDashboardPlaces{}
			} else {
				work.plans = unavailableDashboardPlans{}
			}
			audit := dashapi.CardSource{ID: dashapi.AuditActivity, OrganisationWide: true, Buckets: []dashapi.BucketSource{{
				ID: dashboardRecent, Open: func(context.Context, dashapi.Scope) (dashapi.Opened, error) {
					return dashapi.Opened{Query: func(context.Context, dashapi.Window) (dashapi.Selection, error) {
						return dashapi.Selection{Count: 1, Items: []dashapi.Item{{ID: "event-1"}}}, nil
					}}, nil
				},
			}}}
			service, err := dashboard.New(work.sites, append(work.cards(), audit))
			if err != nil {
				t.Fatal(err)
			}
			ctx := work.bind(dashboardAppContext(t, func(kernel.Action, kernel.SRN) bool { return true }))
			snapshot, err := service.Snapshot(ctx, dashapi.Scope{})
			if err != nil {
				t.Fatal(err)
			}
			status := map[dashapi.CardID]bool{}
			for _, card := range snapshot.Cards {
				status[card.ID] = card.Unavailable
			}
			if status[dashapi.WorkplaceCoverage] != (source == "places") || !status[dashapi.FloorPlanStatus] ||
				dashboardCounts(snapshot)[dashapi.AuditActivity][dashboardRecent] != 1 {
				t.Fatalf("unrelated card lost during %s outage: %+v", source, snapshot)
			}
			page, err := service.Items(ctx, dashapi.PageRequest{Card: dashapi.AuditActivity, Bucket: dashboardRecent})
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("independent audit page: %+v, %v", page, err)
			}
			if source == "places" {
				_, err = service.Snapshot(ctx, dashapi.Scope{SiteID: "north"})
				if !errors.Is(err, dashapi.ErrUnavailable) {
					t.Fatalf("cannot verify a site during the places outage: %v", err)
				}
			}
		})
	}
}
