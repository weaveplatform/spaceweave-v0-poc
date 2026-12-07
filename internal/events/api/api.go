// Package api publishes the Events module's contract: the audit log read
// from the outbox, the event catalogue, and event subscriptions, which
// send matching events to a URL, signed.
package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Query picks audit log entries; see the operator contract's listEvents.
type Query struct {
	Type, Actor, Subject string
	Since, Until         time.Time
	Cursor               string
	Limit                int
}

// Item is one audit log entry: the event, said as a sentence, with the
// names of who and what.
type Item struct {
	Event       kernel.Event `json:"event"`
	Summary     string       `json:"summary"`
	ActorName   string       `json:"actorName"`
	SubjectName string       `json:"subjectName,omitempty"`
	Area        string       `json:"area"`
	Outcome     string       `json:"outcome,omitempty"`
}

// Page is a page of the audit log, newest first; Next is the cursor of
// the next, older page, empty on the last.
type Page struct {
	Events []Item `json:"events"`
	Next   string `json:"next,omitempty"`
}

// SubscriptionInput is what an administrator sets on a subscription.
// Enabled nil is true.
type SubscriptionInput struct {
	URL         string   `json:"url"`
	Description string   `json:"description"`
	EventTypes  []string `json:"eventTypes"`
	Enabled     *bool    `json:"enabled"`
}

// Why Spaceweave turned a subscription off.
const DisabledFailing = "failing"

// Subscription sends events whose type matches EventTypes to URL.
type Subscription struct {
	ID                      string     `json:"id"`
	SRN                     kernel.SRN `json:"srn"`
	URL                     string     `json:"url"`
	Description             string     `json:"description"`
	EventTypes              []string   `json:"eventTypes"`
	Enabled                 bool       `json:"enabled"`
	DisabledReason          string     `json:"disabledReason,omitempty"`
	FailingSince            *time.Time `json:"failingSince,omitempty"`
	SecretHint              string     `json:"secretHint,omitempty"`
	PreviousSecretExpiresAt *time.Time `json:"previousSecretExpiresAt,omitempty"`
	CreatedAt               time.Time  `json:"createdAt"`
	UpdatedAt               time.Time  `json:"updatedAt"`
	Version                 int        `json:"version"`
}

// Issued is a subscription with its signing secret, shown only once.
type Issued struct {
	Subscription Subscription `json:"subscription"`
	Secret       string       `json:"secret"`
}

// Delivery statuses.
const (
	DeliveryPending   = "pending"
	DeliveryRetrying  = "retrying"
	DeliverySucceeded = "succeeded"
	// DeliveryFailed is a delivery given up on after the retry window.
	DeliveryFailed = "failed"
)

// Attempt is one try at delivering: the receiver's status, absent when it
// couldn't be reached, and how long it took.
type Attempt struct {
	At        time.Time `json:"at"`
	Status    *int      `json:"status,omitempty"`
	LatencyMS int       `json:"latencyMs"`
	Error     string    `json:"error,omitempty"`
}

// Delivery is one event on its way to one subscription.
type Delivery struct {
	ID            string     `json:"id"`
	EventID       string     `json:"eventId"`
	EventType     string     `json:"eventType"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	CreatedAt     time.Time  `json:"createdAt"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	AttemptLog    []Attempt  `json:"attemptLog"`
}

// Service is the audit log and event subscriptions. Every method decides
// the caller's permission itself.
type Service interface {
	Events(ctx context.Context, q Query) (Page, error)
	EventTypes(ctx context.Context) ([]kernel.EventType, error)

	Subscriptions(ctx context.Context) ([]Subscription, error)
	Subscription(ctx context.Context, id string) (Subscription, error)
	// CreateSubscription answers with the signing secret, never shown
	// again.
	CreateSubscription(ctx context.Context, in SubscriptionInput) (Issued, error)
	UpdateSubscription(ctx context.Context, id string, basedOn int, in SubscriptionInput) (Subscription, error)
	DeleteSubscription(ctx context.Context, id string) error
	// RotateSecret makes a new secret; the old one signs too for a day.
	RotateSecret(ctx context.Context, id string) (Issued, error)
	// Test sends a test event to the subscription alone, and answers with
	// its id.
	Test(ctx context.Context, id string) (string, error)
	Deliveries(ctx context.Context, id string) ([]Delivery, error)
	Redeliver(ctx context.Context, subscriptionID, deliveryID string) (Delivery, error)
}

// Directory names what events refer to: "kind/id" to a display name, as
// one module knows them now.
type Directory func(ctx context.Context) (map[string]string, error)

// SubscriptionEvent is about a subscription.
type SubscriptionEvent struct {
	Subscription string `json:"subscription"`
}

// SubscriptionFields are what an administrator changes.
type SubscriptionFields struct {
	URL         *string   `json:"url,omitempty"`
	Description *string   `json:"description,omitempty"`
	EventTypes  *[]string `json:"eventTypes,omitempty"`
	Enabled     *bool     `json:"enabled,omitempty"`
}

// SubscriptionChanged is a subscription created, changed or deleted: what
// it is now, or was, and for a change the earlier values.
type SubscriptionChanged struct {
	Subscription string `json:"subscription"`
	SubscriptionFields
	Previous *SubscriptionFields `json:"previous,omitempty"`
}

// SubscriptionDisabled is a subscription Spaceweave turned off.
type SubscriptionDisabled struct {
	Subscription string    `json:"subscription"`
	Reason       string    `json:"reason"`
	FailingSince time.Time `json:"failingSince"`
}

func sub(n kernel.Names, id string) string { return n.Ref("event-subscription", id) }

// The Events module's own event types.
var (
	EventSubscriptionCreated = kernel.DefineEvent("events", "subscription", "created", 1,
		"An event subscription was created",
		func(n kernel.Names, e kernel.Event, d SubscriptionChanged) string {
			return n.Actor(e.Actor) + " started sending events to " + sub(n, d.Subscription)
		})
	EventSubscriptionUpdated = kernel.DefineEvent("events", "subscription", "updated", 1,
		"An event subscription was changed, turned on or turned off",
		func(n kernel.Names, e kernel.Event, d SubscriptionChanged) string {
			switch {
			case d.Enabled != nil && *d.Enabled:
				return n.Actor(e.Actor) + " turned on sending events to " + sub(n, d.Subscription)
			case d.Enabled != nil:
				return n.Actor(e.Actor) + " turned off sending events to " + sub(n, d.Subscription)
			}
			return n.Actor(e.Actor) + " changed the event subscription " + sub(n, d.Subscription)
		})
	EventSubscriptionDeleted = kernel.DefineEvent("events", "subscription", "deleted", 1,
		"An event subscription was deleted",
		func(n kernel.Names, e kernel.Event, d SubscriptionChanged) string {
			to := d.Subscription
			if d.URL != nil {
				to = *d.URL
			}
			return n.Actor(e.Actor) + " stopped sending events to " + to
		})
	EventSecretRotated = kernel.DefineEvent("events", "subscription", "secret_rotated", 1,
		"An event subscription's signing secret was replaced",
		func(n kernel.Names, e kernel.Event, d SubscriptionEvent) string {
			return n.Actor(e.Actor) + " replaced the signing secret of " + sub(n, d.Subscription)
		})
	EventSubscriptionDisabled = kernel.DefineEvent("events", "subscription", "disabled", 1,
		"Spaceweave turned off an event subscription whose deliveries had all failed for three days",
		func(n kernel.Names, _ kernel.Event, d SubscriptionDisabled) string {
			return "Spaceweave turned off " + sub(n, d.Subscription) + ": every delivery had failed since " +
				d.FailingSince.Format(time.RFC1123)
		})
	EventSubscriptionTested = kernel.DefineEvent("events", "subscription", "tested", 1,
		"A test event was sent to an event subscription",
		func(n kernel.Names, e kernel.Event, d SubscriptionEvent) string {
			return n.Actor(e.Actor) + " sent a test event to " + sub(n, d.Subscription)
		})
)

// EventTypes are the Events module's entries in the catalogue.
func EventTypes() []kernel.EventType {
	return []kernel.EventType{
		EventSubscriptionCreated.EventType, EventSubscriptionUpdated.EventType, EventSubscriptionDeleted.EventType,
		EventSecretRotated.EventType, EventSubscriptionDisabled.EventType, EventSubscriptionTested.EventType,
	}
}

// Body is the JSON a delivery sends: the event's envelope.
func Body(e kernel.Event) ([]byte, error) { return json.Marshal(e) } //nolint:wrapcheck // an event always encodes
