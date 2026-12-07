package sdk

import (
	"context"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// Events is a page of the audit log, newest first; pass its Next as the
// cursor of the next page.
func (c *Client) Events(ctx context.Context, params *operator.ListEventsParams) (*operator.EventPage, error) {
	return decoded[operator.EventPage](c.Operator.ListEvents(ctx, params))
}

// EventTypes is every event type the server records.
func (c *Client) EventTypes(ctx context.Context) (*operator.EventTypeList, error) {
	return decoded[operator.EventTypeList](c.Operator.ListEventTypes(ctx))
}

// EventSubscriptions is every event subscription.
func (c *Client) EventSubscriptions(ctx context.Context) (*operator.EventSubscriptionList, error) {
	return decoded[operator.EventSubscriptionList](c.Operator.ListEventSubscriptions(ctx))
}

// CreateEventSubscription starts sending matching events to a URL. The
// signing secret is returned only now.
func (c *Client) CreateEventSubscription(ctx context.Context, in operator.EventSubscriptionInput) (*operator.CreatedEventSubscription, error) {
	return decoded[operator.CreatedEventSubscription](c.Operator.CreateEventSubscription(ctx, in))
}

// EventSubscription is one subscription; its Version is the basedOn a
// change to it names.
func (c *Client) EventSubscription(ctx context.Context, id string) (*operator.EventSubscription, error) {
	return decoded[operator.EventSubscription](c.Operator.GetEventSubscription(ctx, id))
}

// UpdateEventSubscription changes a subscription's URL, description,
// event types or whether it sends.
func (c *Client) UpdateEventSubscription(
	ctx context.Context, id string, basedOn int, in operator.EventSubscriptionInput,
) (*operator.EventSubscription, error) {
	return decoded[operator.EventSubscription](c.Operator.UpdateEventSubscription(ctx, id,
		&operator.UpdateEventSubscriptionParams{BasedOn: basedOn}, in))
}

// DeleteEventSubscription stops sending to a URL and forgets its deliveries.
func (c *Client) DeleteEventSubscription(ctx context.Context, id string) error {
	return closed(checked(c.Operator.DeleteEventSubscription(ctx, id)))
}

// RotateEventSubscriptionSecret makes a new signing secret, returned only
// now; the old one goes on signing alongside it for a day.
func (c *Client) RotateEventSubscriptionSecret(ctx context.Context, id string) (*operator.CreatedEventSubscription, error) {
	return decoded[operator.CreatedEventSubscription](c.Operator.RotateEventSubscriptionSecret(ctx, id))
}

// TestEventSubscription sends the subscription a test event, and says
// which.
func (c *Client) TestEventSubscription(ctx context.Context, id string) (*operator.EventTestResult, error) {
	return decoded[operator.EventTestResult](c.Operator.TestEventSubscription(ctx, id))
}

// EventDeliveries are a subscription's latest deliveries, newest first,
// each with its attempts.
func (c *Client) EventDeliveries(ctx context.Context, id string) (*operator.EventDeliveryList, error) {
	return decoded[operator.EventDeliveryList](c.Operator.ListEventDeliveries(ctx, id))
}

// RedeliverEvent sends a delivery again now.
func (c *Client) RedeliverEvent(ctx context.Context, id, deliveryID string) (*operator.EventDelivery, error) {
	return decoded[operator.EventDelivery](c.Operator.RedeliverEvent(ctx, id, deliveryID))
}
