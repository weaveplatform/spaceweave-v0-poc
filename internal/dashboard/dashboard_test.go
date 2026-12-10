package dashboard

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

const (
	review api.BucketID = "review"
	failed api.BucketID = "failed"
	active api.BucketID = "active"
)

var errSource = errors.New("test source failure")

type dashboardAuthorizer struct {
	allowed map[kernel.SRN]bool
	err     error
}

func (a *dashboardAuthorizer) Authorize(_ context.Context, _ kernel.Action, resource kernel.SRN) (kernel.Decision, error) {
	if a.err != nil {
		return kernel.Decision{}, a.err
	}
	if a.allowed[resource] {
		return kernel.Decision{Outcome: kernel.Allowed}, nil
	}
	return kernel.Decision{Outcome: kernel.ImplicitDeny}, nil
}

func (*dashboardAuthorizer) Places(context.Context) (kernel.PlaceTree, error) {
	return kernel.PlaceTree{}, nil
}

func dashboardContext(t *testing.T, id string, authorizer *dashboardAuthorizer) context.Context {
	t.Helper()
	ctx := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: id, Kind: kernel.KindUser})
	return kernel.WithAuthorizer(ctx, authorizer)
}

func openRows(id api.BucketID, resource kernel.SRN, rows []api.Item) api.BucketSource {
	return api.BucketSource{ID: id, Open: func(ctx context.Context, _ api.Scope) (api.Opened, error) {
		allowed, err := Allowed(ctx, kernel.GetFloorPlan, resource)
		if err != nil || !allowed {
			return api.Opened{}, err
		}
		return api.Opened{Query: func(_ context.Context, window api.Window) (api.Selection, error) {
			return ResourcePage(slices.Clone(rows), window), nil
		}}, nil
	}}
}

func buildDashboard(t *testing.T, cards []api.CardSource) *Service {
	t.Helper()
	service, err := New(func(context.Context) ([]api.Site, error) {
		return []api.Site{{ID: "south", Name: "South"}, {ID: "north", Name: "North"}}, nil
	}, cards)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestUnitDashboardScopeAndAvailability(t *testing.T) {
	az := &dashboardAuthorizer{allowed: map[kernel.SRN]bool{"visible": true}}
	ctx := dashboardContext(t, "person-one", az)
	reviewSource := openRows(review, "visible", nil)
	siteOpen := reviewSource.Open
	reviewSource.Open = func(ctx context.Context, scope api.Scope) (api.Opened, error) {
		if scope.SiteID != "north" {
			t.Fatalf("received site scope %+v", scope)
		}
		return siteOpen(ctx, scope)
	}
	outage := api.BucketSource{ID: failed, Open: func(context.Context, api.Scope) (api.Opened, error) {
		return api.Opened{Query: func(context.Context, api.Window) (api.Selection, error) {
			return api.Selection{}, errSource
		}}, nil
	}}
	global := openRows(active, "visible", []api.Item{{ID: "person-two", Name: "Two"}})
	globalOpen := global.Open
	global.PreviewLimit = 5
	global.Open = func(ctx context.Context, scope api.Scope) (api.Opened, error) {
		if scope.SiteID != "" {
			t.Fatalf("organisation-wide bucket received %q", scope.SiteID)
		}
		return globalOpen(ctx, scope)
	}
	service := buildDashboard(t, []api.CardSource{
		{ID: api.FloorPlanStatus, Buckets: []api.BucketSource{reviewSource, openRows(failed, "denied", nil)}},
		{ID: api.NeedsAttention, Buckets: []api.BucketSource{outage}},
		{ID: api.PeopleAccess, OrganisationWide: true, Buckets: []api.BucketSource{global}},
		{ID: api.AuditActivity, OrganisationWide: true, Buckets: []api.BucketSource{openRows(active, "denied", nil)}},
	})
	scope := api.Scope{SiteID: "north"}
	snapshot, err := service.Snapshot(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.AsOf.IsZero() || snapshot.Scope != scope || len(snapshot.Sites) != 2 || snapshot.Sites[0].ID != "north" {
		t.Fatalf("bad scope or site choices: %+v", snapshot)
	}
	if len(snapshot.Cards) != 3 {
		t.Fatalf("expected only three eligible cards: %+v", snapshot.Cards)
	}
	site, unavailable, people := snapshot.Cards[0], snapshot.Cards[1], snapshot.Cards[2]
	if site.ID != api.FloorPlanStatus || site.OrganisationWide || len(site.Buckets) != 1 || site.Buckets[0].ID != review || site.Buckets[0].Count != 0 {
		t.Fatalf("expected only the eligible empty bucket: %+v", site)
	}
	if unavailable.ID != api.NeedsAttention || !unavailable.Unavailable || len(unavailable.Buckets) != 0 {
		t.Fatalf("expected an explicitly unavailable card: %+v", unavailable)
	}
	if people.ID != api.PeopleAccess || !people.OrganisationWide || people.Buckets[0].Count != 1 || len(people.Buckets[0].Items) != 1 {
		t.Fatalf("expected the working global card and preview: %+v", people)
	}

	request := api.PageRequest{Scope: scope, Card: api.FloorPlanStatus, Bucket: failed, Cursor: "broken"}
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrCard) {
		t.Fatalf("bucket eligibility must precede cursor validation: %v", err)
	}
	request.Scope.SiteID = "hidden"
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrSite) {
		t.Fatalf("site eligibility must precede cursor validation: %v", err)
	}
	if _, err := service.Snapshot(ctx, request.Scope); !errors.Is(err, api.ErrSite) {
		t.Fatalf("hidden snapshot site: %v", err)
	}
	request = api.PageRequest{Scope: scope, Card: api.NeedsAttention, Bucket: failed}
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrUnavailable) {
		t.Fatalf("expected an unavailable page: %v", err)
	}
	request.Card = "unknown"
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrCard) {
		t.Fatalf("expected unknown card error: %v", err)
	}
	request.Card, request.Bucket = api.FloorPlanStatus, "unknown"
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrBucket) {
		t.Fatalf("expected unknown bucket error: %v", err)
	}
	az.err = errSource
	if _, err := service.Snapshot(ctx, scope); !errors.Is(err, errSource) {
		t.Fatalf("authorizer errors must survive: %v", err)
	}
	request.Bucket = review
	if _, err := service.Items(ctx, request); !errors.Is(err, errSource) {
		t.Fatalf("page eligibility errors must survive: %v", err)
	}
	if _, err := Allowed(t.Context(), kernel.GetFloorPlan, "visible"); !errors.Is(err, errAuthorizer) {
		t.Fatalf("missing authorizer should be an error: %v", err)
	}
	if _, err := service.Snapshot(t.Context(), scope); !errors.Is(err, kernel.ErrUnauthenticated) {
		t.Fatalf("anonymous principal: %v", err)
	}
	app := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "app", Kind: kernel.KindApplication})
	if _, err := service.Items(app, request); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("application principal: %v", err)
	}
}

func TestUnitDashboardCursorBindings(t *testing.T) {
	az := &dashboardAuthorizer{allowed: map[kernel.SRN]bool{"visible": true}}
	ctx := dashboardContext(t, "person-one", az)
	rows := []api.Item{
		{ID: "four", Name: "B"}, {ID: "three", Name: "A"}, {ID: "two", Name: "A"}, {ID: "one", Name: "A"},
	}
	service := buildDashboard(t, []api.CardSource{
		{ID: api.FloorPlanStatus, Buckets: []api.BucketSource{openRows(review, "visible", rows), openRows(failed, "visible", rows)}},
		{ID: api.PeopleAccess, OrganisationWide: true, Buckets: []api.BucketSource{openRows(review, "visible", rows)}},
		{ID: api.AuditActivity, OrganisationWide: true, Buckets: []api.BucketSource{openRows(review, "visible", rows)}},
	})
	request := api.PageRequest{Scope: api.Scope{SiteID: "north"}, Card: api.PeopleAccess, Bucket: review, Limit: 2}
	first, err := service.Items(ctx, request)
	if err != nil || first.NextCursor == "" || !slices.Equal(itemIDs(first.Items), []string{"one", "three"}) {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	request.Cursor = first.NextCursor
	next, err := service.Items(ctx, request)
	if err != nil || next.NextCursor != "" || !slices.Equal(itemIDs(next.Items), []string{"two", "four"}) {
		t.Fatalf("second page: %+v, %v", next, err)
	}
	snapshot, err := service.Snapshot(ctx, request.Scope)
	if err != nil || snapshot.Cards[1].Buckets[0].Count != len(first.Items)+len(next.Items) {
		t.Fatalf("count does not match complete page walk: %+v, %v", snapshot, err)
	}
	for _, tc := range []struct {
		name string
		edit func(*api.PageRequest)
	}{
		{"organisation-wide site", func(r *api.PageRequest) { r.Scope.SiteID = "south" }},
		{"all sites", func(r *api.PageRequest) { r.Scope.SiteID = "" }},
		{"card", func(r *api.PageRequest) { r.Card = api.AuditActivity }},
		{"malformed", func(r *api.PageRequest) { r.Cursor = "!!" }},
		{"noncanonical", func(r *api.PageRequest) { r.Cursor += "\n" }},
		{"tampered", func(r *api.PageRequest) {
			raw, decodeErr := base64.RawURLEncoding.DecodeString(r.Cursor)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}
			raw[len(raw)-1] ^= 1
			r.Cursor = base64.RawURLEncoding.EncodeToString(raw)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := request
			tc.edit(&page)
			if _, err := service.Items(ctx, page); !errors.Is(err, api.ErrCursor) {
				t.Fatalf("expected invalid cursor: %v", err)
			}
		})
	}
	other := dashboardContext(t, "person-two", az)
	if _, err := service.Items(other, request); !errors.Is(err, api.ErrCursor) {
		t.Fatalf("different caller must not be able to reuse the cursor: %v", err)
	}
	local := request
	local.Card, local.Cursor = api.FloorPlanStatus, ""
	localFirst, err := service.Items(ctx, local)
	if err != nil || localFirst.NextCursor == "" {
		t.Fatalf("local first page: %+v, %v", localFirst, err)
	}
	local.Bucket, local.Cursor = failed, localFirst.NextCursor
	if _, err := service.Items(ctx, local); !errors.Is(err, api.ErrCursor) {
		t.Fatalf("different bucket must reject the cursor: %v", err)
	}

	az.allowed["visible"] = false
	if _, err := service.Items(ctx, request); !errors.Is(err, api.ErrCard) {
		t.Fatalf("changed grants must be checked before the cursor: %v", err)
	}
	az.allowed["visible"] = true

	many := make([]api.Item, 101)
	for i := range many {
		many[i] = api.Item{ID: fmt.Sprintf("%03d", i), Name: "same"}
	}
	service = buildDashboard(t, []api.CardSource{{ID: api.PeopleAccess, Buckets: []api.BucketSource{openRows(review, "visible", many)}}})
	request.Cursor = ""
	for _, tc := range []struct {
		name  string
		limit int
		want  int
		err   error
	}{
		{"default", 0, api.DefaultLimit, nil},
		{"maximum", api.MaxLimit, api.MaxLimit, nil},
		{"over maximum", api.MaxLimit + 1, 0, api.ErrLimit},
		{"negative", -1, 0, api.ErrLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := request
			page.Limit = tc.limit
			result, err := service.Items(ctx, page)
			if !errors.Is(err, tc.err) || len(result.Items) != tc.want {
				t.Fatalf("limit %d: got %d items and error %v", page.Limit, len(result.Items), err)
			}
		})
	}
}

func itemIDs(items []api.Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}
