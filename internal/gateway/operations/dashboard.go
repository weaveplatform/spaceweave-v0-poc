package operations

import (
	"context"
	"errors"
	"net/http"

	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

const dashboardCacheControl = "private, no-store"

func (s *Server) GetAdminDashboard(
	ctx context.Context, req operator.GetAdminDashboardRequestObject,
) (operator.GetAdminDashboardResponseObject, error) {
	if s.Dashboard == nil {
		return nil, dashboardFailure(dashapi.ErrCard)
	}
	scope, err := dashboardScope(req.Params.SiteId)
	if err != nil {
		return nil, err
	}
	snapshot, err := s.Dashboard.Snapshot(ctx, scope)
	if err != nil {
		return nil, dashboardFailure(err)
	}
	return operator.GetAdminDashboard200JSONResponse{
		Body:    dashboardSnapshot(snapshot),
		Headers: operator.GetAdminDashboard200ResponseHeaders{CacheControl: new(dashboardCacheControl)},
	}, nil
}

func (s *Server) ListAdminDashboardCardItems(
	ctx context.Context, req operator.ListAdminDashboardCardItemsRequestObject,
) (operator.ListAdminDashboardCardItemsResponseObject, error) {
	if s.Dashboard == nil {
		return nil, dashboardFailure(dashapi.ErrCard)
	}
	scope, err := dashboardScope(req.Params.SiteId)
	if err != nil {
		return nil, err
	}
	q := dashapi.PageRequest{Scope: scope, Card: dashapi.CardID(req.CardId), Bucket: dashapi.BucketID(req.Params.Bucket)}
	if req.Params.Limit != nil {
		if *req.Params.Limit < 1 || *req.Params.Limit > dashapi.MaxLimit {
			return nil, dashboardFailure(dashapi.ErrLimit)
		}
		q.Limit = *req.Params.Limit
	}
	if req.Params.Cursor != nil {
		if *req.Params.Cursor == "" {
			return nil, dashboardFailure(dashapi.ErrCursor)
		}
		q.Cursor = *req.Params.Cursor
	}
	page, err := s.Dashboard.Items(ctx, q)
	if err != nil {
		return nil, dashboardFailure(err)
	}
	return operator.ListAdminDashboardCardItems200JSONResponse{
		Body: operator.AdminDashboardItemsPage{
			Items: dashboardItems(page.Items), NextCursor: dashboardOptional(page.NextCursor),
		},
		Headers: operator.ListAdminDashboardCardItems200ResponseHeaders{CacheControl: new(dashboardCacheControl)},
	}, nil
}

func dashboardScope(site *string) (dashapi.Scope, error) {
	if site == nil {
		return dashapi.Scope{}, nil
	}
	if *site == "" {
		return dashapi.Scope{}, dashboardBadRequest("Omit siteId to include all permitted sites.")
	}
	return dashapi.Scope{SiteID: *site}, nil
}

func (s *Server) GetMyAdminDashboardView(
	ctx context.Context, _ operator.GetMyAdminDashboardViewRequestObject,
) (operator.GetMyAdminDashboardViewResponseObject, error) {
	if s.Dashboard == nil {
		return nil, dashboardFailure(dashapi.ErrCard)
	}
	view, err := s.Dashboard.View(ctx)
	if err != nil {
		return nil, dashboardFailure(err)
	}
	return operator.GetMyAdminDashboardView200JSONResponse{
		Body:    dashboardView(view),
		Headers: operator.GetMyAdminDashboardView200ResponseHeaders{CacheControl: new(dashboardCacheControl)},
	}, nil
}

type dashboardLayoutBody struct {
	Columns *int `json:"columns"`
	Cards   *[]struct {
		CardID  *dashapi.CardID `json:"cardId"`
		Column  *int            `json:"column"`
		Visible *bool           `json:"visible"`
	} `json:"cards"`
}

func readDashboardLayout(ctx context.Context) (dashapi.Layout, error) {
	var body dashboardLayoutBody
	if err := decodeStrict(ctx, &body); err != nil {
		return dashapi.Layout{}, err
	}
	if body.Columns == nil || body.Cards == nil {
		return dashapi.Layout{}, dashboardBadRequest("A layout requires columns and cards.")
	}
	if len(*body.Cards) > 5 {
		return dashapi.Layout{}, &httpkit.Error{Status: http.StatusUnprocessableEntity, Slug: "invalid-input", Detail: "A layout supports at most five cards."}
	}
	cards := make([]dashapi.Placement, 0, len(*body.Cards))
	for _, p := range *body.Cards {
		if p.CardID == nil || p.Column == nil || p.Visible == nil {
			return dashapi.Layout{}, dashboardBadRequest("Each card requires cardId, column and visible.")
		}
		cards = append(cards, dashapi.Placement{CardID: *p.CardID, Column: *p.Column, Visible: *p.Visible})
	}
	return dashapi.Layout{Columns: *body.Columns, Cards: cards}, nil
}

func (s *Server) UpdateMyAdminDashboardView(
	ctx context.Context, req operator.UpdateMyAdminDashboardViewRequestObject,
) (operator.UpdateMyAdminDashboardViewResponseObject, error) {
	if s.Dashboard == nil {
		return nil, dashboardFailure(dashapi.ErrCard)
	}
	if req.Params.BasedOn < 0 {
		return nil, dashboardBadRequest("basedOn must be non-negative.")
	}
	layout, err := readDashboardLayout(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.Dashboard.UpdateView(ctx, req.Params.BasedOn, layout)
	if err != nil {
		return nil, dashboardFailure(err)
	}
	return operator.UpdateMyAdminDashboardView200JSONResponse{
		Body:    dashboardView(view),
		Headers: operator.UpdateMyAdminDashboardView200ResponseHeaders{CacheControl: new(dashboardCacheControl)},
	}, nil
}

func (s *Server) ResetMyAdminDashboardView(
	ctx context.Context, req operator.ResetMyAdminDashboardViewRequestObject,
) (operator.ResetMyAdminDashboardViewResponseObject, error) {
	if s.Dashboard == nil {
		return nil, dashboardFailure(dashapi.ErrCard)
	}
	if req.Params.BasedOn < 0 {
		return nil, dashboardBadRequest("basedOn must be non-negative.")
	}
	view, err := s.Dashboard.ResetView(ctx, req.Params.BasedOn)
	if err != nil {
		return nil, dashboardFailure(err)
	}
	return operator.ResetMyAdminDashboardView200JSONResponse{
		Body:    dashboardView(view),
		Headers: operator.ResetMyAdminDashboardView200ResponseHeaders{CacheControl: new(dashboardCacheControl)},
	}, nil
}

func dashboardOptional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func dashboardItems(items []dashapi.Item) []operator.DashboardItem {
	out := make([]operator.DashboardItem, 0, len(items))
	for _, item := range items {
		row := operator.DashboardItem{Id: item.ID}
		if item.Kind == "" {
			row.AuditEvent = &operator.DashboardAuditEvent{At: item.At, Area: item.Area, Summary: item.Summary}
		} else {
			row.Resource = &operator.DashboardResource{
				Kind: operator.DashboardResourceKind(item.Kind), Name: item.Name,
				SiteId: dashboardOptional(item.SiteID), BuildingId: dashboardOptional(item.BuildingID), FloorId: dashboardOptional(item.FloorID),
			}
		}
		out = append(out, row)
	}
	return out
}

func dashboardSnapshot(snapshot dashapi.Snapshot) operator.AdminDashboardSnapshot {
	out := operator.AdminDashboardSnapshot{
		AsOf: snapshot.AsOf, Cards: make([]operator.DashboardCard, 0, len(snapshot.Cards)),
		SiteChoices: make([]operator.DashboardSite, 0, len(snapshot.Sites)),
		Scope:       operator.DashboardAppliedScope{Kind: "allPermittedSites"},
	}
	if snapshot.Scope.SiteID != "" {
		out.Scope = operator.DashboardAppliedScope{Kind: "site", SiteId: dashboardOptional(snapshot.Scope.SiteID)}
	}
	for _, site := range snapshot.Sites {
		out.SiteChoices = append(out.SiteChoices, operator.DashboardSite{Id: site.ID, Name: site.Name})
	}
	for _, card := range snapshot.Cards {
		out.Cards = append(out.Cards, dashboardCard(card))
	}
	return out
}

func dashboardCard(card dashapi.Card) operator.DashboardCard {
	out := operator.DashboardCard{
		Id: operator.DashboardCardId(card.ID), Scope: "siteBased", Status: "ready",
		Buckets: make([]operator.DashboardBucket, 0, len(card.Buckets)),
	}
	if card.OrganisationWide {
		out.Scope = "organisationWide"
	}
	if card.Unavailable {
		out.Status = "unavailable"
	}
	for _, bucket := range card.Buckets {
		b := operator.DashboardBucket{Id: operator.DashboardBucketId(bucket.ID), Count: bucket.Count}
		if bucket.Items != nil {
			b.Preview = new(dashboardItems(bucket.Items))
		}
		out.Buckets = append(out.Buckets, b)
	}
	return out
}

func dashboardView(view dashapi.View) operator.AdminDashboardView {
	out := operator.AdminDashboardView{
		Version: view.Version, Columns: operator.AdminDashboardViewColumns(view.Columns),
		Cards: make([]operator.DashboardPlacement, 0, len(view.Cards)),
	}
	for _, card := range view.Cards {
		out.Cards = append(out.Cards, operator.DashboardPlacement{CardId: operator.DashboardCardId(card.CardID), Column: card.Column, Visible: card.Visible})
	}
	return out
}

func dashboardBadRequest(detail string) *httpkit.Error {
	return &httpkit.Error{Status: http.StatusBadRequest, Slug: "invalid-request", Detail: detail}
}

func dashboardFailure(err error) *httpkit.Error {
	switch {
	case errors.Is(err, dashapi.ErrSite), errors.Is(err, dashapi.ErrCard):
		return &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "The dashboard resource is unavailable."}
	case errors.Is(err, dashapi.ErrBucket):
		return &httpkit.Error{Status: http.StatusUnprocessableEntity, Slug: "invalid-input", Detail: "The card does not support that bucket."}
	case errors.Is(err, dashapi.ErrCursor):
		return dashboardBadRequest("The pagination cursor is invalid for this dashboard request.")
	case errors.Is(err, dashapi.ErrLimit):
		return dashboardBadRequest("The limit must be between 1 and 100.")
	case errors.Is(err, dashapi.ErrUnavailable):
		return &httpkit.Error{Status: http.StatusServiceUnavailable, Slug: "temporarily-unavailable", Detail: "The dashboard source is temporarily unavailable."}
	}
	return httpkit.Failure(err, httpkit.Words{Stale: "The dashboard view has changed. Reload the view before saving or resetting."})
}
