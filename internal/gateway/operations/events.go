package operations

import (
	"context"
	"net/http"

	evapi "github.com/weaveplatform/spaceweave/internal/events/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// eventsFailure says what went wrong in the operator's terms.
func eventsFailure(err error) error {
	return httpkit.Failure(err, httpkit.Words{ //nolint:wrapcheck // the public problem itself
		NotFound:    "There is no such event subscription or delivery.",
		Unavailable: "The audit log and event subscriptions are temporarily unavailable.",
	})
}

// evented runs fn after checking events are recorded here, decoding the
// body into In when it has one, and converts its result into Out.
func evented[Out, In any](ctx context.Context, s *Server, body bool, fn func(In) (any, error)) (Out, error) {
	var zero Out
	if s.Events == nil {
		return zero, &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "Events are not recorded here."}
	}
	var in In
	if body {
		if err := decodeStrict(ctx, &in); err != nil {
			return zero, err
		}
	}
	v, err := fn(in)
	if err != nil {
		return zero, eventsFailure(err)
	}
	return as[Out](v)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// ListEvents is a page of the audit log.
func (s *Server) ListEvents(ctx context.Context, req operator.ListEventsRequestObject) (operator.ListEventsResponseObject, error) {
	out, err := evented[operator.EventPage](ctx, s, false, func(struct{}) (any, error) {
		p := req.Params
		return s.Events.Events(ctx, evapi.Query{
			Type: deref(p.Type), Actor: deref(p.Actor), Subject: deref(p.Subject), Since: deref(p.Since),
			Until: deref(p.Until), Cursor: deref(p.Cursor), Limit: deref(p.Limit),
		})
	})
	return operator.ListEvents200JSONResponse(out), err
}

// ListEventTypes is the event catalogue.
func (s *Server) ListEventTypes(ctx context.Context, _ operator.ListEventTypesRequestObject) (operator.ListEventTypesResponseObject, error) {
	out, err := evented[operator.EventTypeList](ctx, s, false, func(struct{}) (any, error) {
		ts, err := s.Events.EventTypes(ctx)
		return map[string]any{"eventTypes": ts}, err //nolint:wrapcheck // evented answers it
	})
	return operator.ListEventTypes200JSONResponse(out), err
}

// ListEventSubscriptions is every subscription.
func (s *Server) ListEventSubscriptions(
	ctx context.Context, _ operator.ListEventSubscriptionsRequestObject,
) (operator.ListEventSubscriptionsResponseObject, error) {
	out, err := evented[operator.EventSubscriptionList](ctx, s, false, func(struct{}) (any, error) {
		subs, err := s.Events.Subscriptions(ctx)
		return map[string]any{"subscriptions": subs}, err //nolint:wrapcheck // evented answers it
	})
	return operator.ListEventSubscriptions200JSONResponse(out), err
}

// CreateEventSubscription starts sending events to a URL.
func (s *Server) CreateEventSubscription(
	ctx context.Context, _ operator.CreateEventSubscriptionRequestObject,
) (operator.CreateEventSubscriptionResponseObject, error) {
	out, err := evented[operator.CreatedEventSubscription](ctx, s, true, func(in evapi.SubscriptionInput) (any, error) {
		return s.Events.CreateSubscription(ctx, in)
	})
	return operator.CreateEventSubscription201JSONResponse(out), err
}

// GetEventSubscription is one subscription.
func (s *Server) GetEventSubscription(
	ctx context.Context, req operator.GetEventSubscriptionRequestObject,
) (operator.GetEventSubscriptionResponseObject, error) {
	out, err := evented[operator.EventSubscription](ctx, s, false, func(struct{}) (any, error) {
		return s.Events.Subscription(ctx, req.SubscriptionId)
	})
	return operator.GetEventSubscription200JSONResponse(out), err
}

// UpdateEventSubscription changes a subscription.
func (s *Server) UpdateEventSubscription(
	ctx context.Context, req operator.UpdateEventSubscriptionRequestObject,
) (operator.UpdateEventSubscriptionResponseObject, error) {
	out, err := evented[operator.EventSubscription](ctx, s, true, func(in evapi.SubscriptionInput) (any, error) {
		return s.Events.UpdateSubscription(ctx, req.SubscriptionId, req.Params.BasedOn, in)
	})
	return operator.UpdateEventSubscription200JSONResponse(out), err
}

// DeleteEventSubscription stops sending to a URL.
func (s *Server) DeleteEventSubscription(
	ctx context.Context, req operator.DeleteEventSubscriptionRequestObject,
) (operator.DeleteEventSubscriptionResponseObject, error) {
	_, err := evented[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Events.DeleteSubscription(ctx, req.SubscriptionId)
	})
	return operator.DeleteEventSubscription204Response{}, err
}

// RotateEventSubscriptionSecret makes a new signing secret.
func (s *Server) RotateEventSubscriptionSecret(
	ctx context.Context, req operator.RotateEventSubscriptionSecretRequestObject,
) (operator.RotateEventSubscriptionSecretResponseObject, error) {
	out, err := evented[operator.CreatedEventSubscription](ctx, s, false, func(struct{}) (any, error) {
		return s.Events.RotateSecret(ctx, req.SubscriptionId)
	})
	return operator.RotateEventSubscriptionSecret200JSONResponse(out), err
}

// TestEventSubscription sends a test event.
func (s *Server) TestEventSubscription(
	ctx context.Context, req operator.TestEventSubscriptionRequestObject,
) (operator.TestEventSubscriptionResponseObject, error) {
	out, err := evented[operator.EventTestResult](ctx, s, false, func(struct{}) (any, error) {
		id, err := s.Events.Test(ctx, req.SubscriptionId)
		return map[string]any{"eventId": id}, err //nolint:wrapcheck // evented answers it
	})
	return operator.TestEventSubscription202JSONResponse(out), err
}

// ListEventDeliveries is a subscription's delivery log.
func (s *Server) ListEventDeliveries(
	ctx context.Context, req operator.ListEventDeliveriesRequestObject,
) (operator.ListEventDeliveriesResponseObject, error) {
	out, err := evented[operator.EventDeliveryList](ctx, s, false, func(struct{}) (any, error) {
		ds, err := s.Events.Deliveries(ctx, req.SubscriptionId)
		return map[string]any{"deliveries": ds}, err //nolint:wrapcheck // evented answers it
	})
	return operator.ListEventDeliveries200JSONResponse(out), err
}

// RedeliverEvent sends a delivery again.
func (s *Server) RedeliverEvent(ctx context.Context, req operator.RedeliverEventRequestObject) (operator.RedeliverEventResponseObject, error) {
	out, err := evented[operator.EventDelivery](ctx, s, false, func(struct{}) (any, error) {
		return s.Events.Redeliver(ctx, req.SubscriptionId, req.DeliveryId)
	})
	return operator.RedeliverEvent202JSONResponse(out), err
}
