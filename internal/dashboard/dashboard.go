// Package dashboard builds contextual, authorisation-scoped dashboard reads.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type Service struct {
	cursor cursorCodec
	sites  api.SiteSource
	cards  []api.CardSource
}

func New(sites api.SiteSource, cards []api.CardSource) (*Service, error) {
	cursor, err := newCursorCodec()
	if err != nil {
		return nil, err
	}
	return &Service{cursor: cursor, sites: sites, cards: cards}, nil
}

// Allowed asks for a real action and resource decision. The dashboard never
// treats a missing or failing authorizer as either a grant or a policy denial.
func Allowed(ctx context.Context, action kernel.Action, resource kernel.SRN) (bool, error) {
	authorizer, ok := kernel.AuthorizerFrom(ctx)
	if !ok {
		return false, errAuthorizer
	}
	decision, err := authorizer.Authorize(ctx, action, resource)
	if err != nil {
		return false, fmt.Errorf("authorize dashboard %s: %w", action, err)
	}
	return decision.Allowed(), nil
}

var errAuthorizer = errors.New("dashboard authorizer is missing")

func person(ctx context.Context) (kernel.Principal, error) {
	principal, ok := kernel.PrincipalFrom(ctx)
	if !ok || principal.Kind == kernel.KindAnonymous {
		return kernel.Principal{}, kernel.ErrUnauthenticated
	}
	if principal.Kind != kernel.KindUser || principal.ID == "" {
		return kernel.Principal{}, kernel.ErrForbidden
	}
	return principal, nil
}

func (s *Service) scope(ctx context.Context, scope api.Scope) ([]api.Site, error) {
	sites, err := s.sites(ctx)
	if err != nil {
		if scope.SiteID == "" && errors.Is(err, api.ErrUnavailable) {
			return nil, nil
		}
		return nil, fmt.Errorf("dashboard site choices: %w", err)
	}
	if scope.SiteID != "" && !slices.ContainsFunc(sites, func(site api.Site) bool { return site.ID == scope.SiteID }) {
		return nil, api.ErrSite
	}
	sites = slices.Clone(sites)
	slices.SortFunc(sites, func(a, b api.Site) int { return compareResource(a.Name, a.ID, b.Name, b.ID) })
	return sites, nil
}

func (s *Service) Snapshot(ctx context.Context, scope api.Scope) (api.Snapshot, error) {
	asOf := time.Now().UTC()
	if _, err := person(ctx); err != nil {
		return api.Snapshot{}, err
	}
	sites, err := s.scope(ctx, scope)
	if err != nil {
		return api.Snapshot{}, err
	}
	snapshot := api.Snapshot{
		AsOf: asOf, Scope: scope, Sites: sites,
		Cards: make([]api.Card, 0, len(s.cards)),
	}
	for _, source := range s.cards {
		card, err := summarize(ctx, source, scope)
		if err != nil {
			return api.Snapshot{}, err
		}
		if card.Unavailable || len(card.Buckets) != 0 {
			snapshot.Cards = append(snapshot.Cards, card)
		}
	}
	return snapshot, nil
}

func summarize(ctx context.Context, source api.CardSource, scope api.Scope) (api.Card, error) {
	card := api.Card{ID: source.ID, OrganisationWide: source.OrganisationWide}
	if source.OrganisationWide {
		scope = api.Scope{}
	}
	for _, bucket := range source.Buckets {
		opened, err := bucket.Open(ctx, scope)
		if err != nil {
			return api.Card{}, fmt.Errorf("dashboard eligibility for %s/%s: %w", source.ID, bucket.ID, err)
		}
		if opened.Query == nil {
			continue
		}
		result, err := opened.Query(ctx, api.Window{Limit: bucket.PreviewLimit})
		if err != nil {
			card.Unavailable = true
			card.Buckets = nil
			return card, nil
		}
		card.Buckets = append(card.Buckets, api.Bucket{ID: bucket.ID, Count: result.Count, Items: result.Items})
	}
	return card, nil
}

func (s *Service) Items(ctx context.Context, request api.PageRequest) (api.Page, error) {
	principal, err := person(ctx)
	if err != nil {
		return api.Page{}, err
	}
	if request.Scope.SiteID != "" {
		if _, err := s.scope(ctx, request.Scope); err != nil {
			return api.Page{}, err
		}
	}
	query, err := s.open(ctx, request)
	if err != nil {
		return api.Page{}, err
	}
	window, err := s.cursor.window(principal.ID, request)
	if err != nil {
		return api.Page{}, err
	}
	result, err := query(ctx, window)
	if err != nil {
		return api.Page{}, fmt.Errorf("%w: %w", api.ErrUnavailable, err)
	}
	page := api.Page{Items: result.Items}
	if result.More && len(result.Items) != 0 {
		page.NextCursor, err = s.cursor.encode(principal.ID, request, result.Items[len(result.Items)-1].Key())
	}
	return page, err
}

func (s *Service) open(ctx context.Context, request api.PageRequest) (api.Query, error) {
	cardAt := slices.IndexFunc(s.cards, func(source api.CardSource) bool { return source.ID == request.Card })
	if cardAt < 0 {
		return nil, api.ErrCard
	}
	card := s.cards[cardAt]
	bucketAt := slices.IndexFunc(card.Buckets, func(source api.BucketSource) bool { return source.ID == request.Bucket })
	if bucketAt < 0 {
		return nil, api.ErrBucket
	}
	scope := request.Scope
	if card.OrganisationWide {
		scope = api.Scope{}
	}
	opened, err := card.Buckets[bucketAt].Open(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("dashboard bucket eligibility: %w", err)
	}
	if opened.Query == nil {
		return nil, api.ErrCard
	}
	return opened.Query, nil
}

// ResourcePage counts and orders the same authorised rows for both summary and
// drill-down. Callers supply fresh, request-owned rows after filtering them.
func ResourcePage(rows []api.Item, window api.Window) api.Selection {
	result := api.Selection{Count: len(rows)}
	if window.Limit == 0 {
		return result
	}
	slices.SortFunc(rows, func(a, b api.Item) int { return compareResource(a.Name, a.ID, b.Name, b.ID) })
	start := 0
	if window.After.ID != "" {
		first, exact := slices.BinarySearchFunc(rows, window.After, func(item api.Item, key api.Key) int {
			return compareResource(item.Name, item.ID, key.Name, key.ID)
		})
		start = first
		if exact {
			start++
		}
	}
	end := min(start+window.Limit, len(rows))
	result.Items = rows[start:end]
	result.More = end < len(rows)
	return result
}

func compareResource(nameA, idA, nameB, idB string) int {
	if order := cmp.Compare(nameA, nameB); order != 0 {
		return order
	}
	return cmp.Compare(idA, idB)
}
