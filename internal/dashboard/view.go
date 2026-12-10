package dashboard

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type ViewStore interface {
	DashboardView(context.Context) (int, []byte, error)
	SaveDashboardView(context.Context, int, []byte) (int, error)
}

type ViewService struct {
	access *Service
	store  ViewStore
}

func NewViews(access *Service, store ViewStore) *ViewService {
	return &ViewService{access: access, store: store}
}

var defaultCards = []api.Placement{
	{CardID: api.NeedsAttention, Column: 1, Visible: true},
	{CardID: api.WorkplaceCoverage, Column: 1, Visible: true},
	{CardID: api.FloorPlanStatus, Column: 1, Visible: true},
	{CardID: api.PeopleAccess, Column: 2, Visible: true},
	{CardID: api.AuditActivity, Column: 2, Visible: true},
}

func (s *Service) eligibleCards(ctx context.Context) (map[api.CardID]bool, error) {
	if _, err := person(ctx); err != nil {
		return nil, err
	}
	eligible := make(map[api.CardID]bool, len(s.cards))
	for _, card := range s.cards {
		for _, bucket := range card.Buckets {
			open, err := bucket.Open(ctx, api.Scope{})
			if err != nil {
				return nil, fmt.Errorf("dashboard view eligibility for %s/%s: %w", card.ID, bucket.ID, err)
			}
			if open.Query != nil {
				eligible[card.ID] = true
				break
			}
		}
	}
	return eligible, nil
}

func (s *ViewService) View(ctx context.Context) (api.View, error) {
	eligible, err := s.access.eligibleCards(ctx)
	if err != nil {
		return api.View{}, err
	}
	version, stored, err := s.store.DashboardView(ctx)
	if err != nil {
		return api.View{}, fmt.Errorf("load personal dashboard view: %w", err)
	}
	layout := api.Layout{Columns: 2}
	if stored != nil {
		if err := json.Unmarshal(stored, &layout); err != nil {
			return api.View{}, fmt.Errorf("decode stored dashboard layout: %w", err)
		}
	}
	return api.View{Version: version, Layout: effectiveLayout(layout, eligible)}, nil
}

func (s *ViewService) UpdateView(ctx context.Context, basedOn int, layout api.Layout) (api.View, error) {
	eligible, err := s.access.eligibleCards(ctx)
	if err != nil {
		return api.View{}, err
	}
	if err := validateLayout(basedOn, layout, eligible); err != nil {
		return api.View{}, err
	}
	layout = effectiveLayout(layout, eligible)
	payload, err := json.Marshal(layout)
	if err != nil {
		return api.View{}, fmt.Errorf("encode dashboard layout: %w", err)
	}
	version, err := s.store.SaveDashboardView(ctx, basedOn, payload)
	if err != nil {
		return api.View{}, fmt.Errorf("save personal dashboard view: %w", err)
	}
	return api.View{Version: version, Layout: layout}, nil
}

func (s *ViewService) ResetView(ctx context.Context, basedOn int) (api.View, error) {
	eligible, err := s.access.eligibleCards(ctx)
	if err != nil {
		return api.View{}, err
	}
	if basedOn < 0 {
		return api.View{}, &kernel.Invalid{Problems: []string{"basedOn must be non-negative"}}
	}
	version, err := s.store.SaveDashboardView(ctx, basedOn, nil)
	if err != nil {
		return api.View{}, fmt.Errorf("reset personal dashboard view: %w", err)
	}
	return api.View{Version: version, Layout: effectiveLayout(api.Layout{Columns: 2}, eligible)}, nil
}

func validateLayout(basedOn int, layout api.Layout, eligible map[api.CardID]bool) error {
	problems := []string{}
	if basedOn < 0 {
		problems = append(problems, "basedOn must be non-negative")
	}
	if layout.Columns != 1 && layout.Columns != 2 {
		problems = append(problems, "columns must be 1 or 2")
	}
	seen := make(map[api.CardID]bool, len(layout.Cards))
	for i, placement := range layout.Cards {
		if !eligible[placement.CardID] || seen[placement.CardID] {
			problems = append(problems, fmt.Sprintf("card %d is ineligible or repeated", i+1))
		}
		seen[placement.CardID] = true
		if placement.Column < 1 || placement.Column > layout.Columns {
			problems = append(problems, fmt.Sprintf("card %d has an invalid column", i+1))
		}
	}
	if len(problems) != 0 {
		return &kernel.Invalid{Problems: problems}
	}
	return nil
}

func effectiveLayout(layout api.Layout, eligible map[api.CardID]bool) api.Layout {
	cards := make([]api.Placement, 0, len(eligible))
	seen := make(map[api.CardID]bool, len(eligible))
	for _, saved := range layout.Cards {
		if eligible[saved.CardID] {
			cards = append(cards, saved)
			seen[saved.CardID] = true
		}
	}
	for _, card := range defaultCards {
		if eligible[card.CardID] && !seen[card.CardID] {
			card.Column = min(card.Column, layout.Columns)
			cards = append(cards, card)
		}
	}
	return api.Layout{Columns: layout.Columns, Cards: cards}
}
