// Package store keeps the Events module's subscriptions, deliveries and
// their attempts (event_* tables). It must be on the outbox's database, so
// a subscription's change and its event commit together.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

//go:embed migrations
var migrations embed.FS

// Migrations are the module's tables.
func Migrations() sqldb.Migrations {
	sub, _ := fs.Sub(migrations, "migrations")
	return sqldb.Migrations{Module: "events", FS: sub}
}

// Store reads and writes subscriptions and deliveries; its methods join
// the transaction their context carries.
type Store struct{ db *sqldb.DB }

// New is a store over db, which has the module's migrations applied.
func New(db *sqldb.DB) *Store { return &Store{db: db} }

// Tx runs fn in one transaction.
func (s *Store) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn) //nolint:wrapcheck // fn's own errors
}

func wrap(what string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return kernel.ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func nullMS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func fromMS(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

// Record is a subscription as stored, with its secrets.
type Record struct {
	api.Subscription
	Secret, PreviousSecret string
	PreviousUntil          *time.Time
}

const subColumns = "id, url, description, event_types, enabled, disabled_reason, failing_since, secret, " +
	"previous_secret, previous_expires_at, created_at, updated_at, version"

func scanSub(row interface{ Scan(...any) error }) (Record, error) {
	var (
		r                Record
		types            string
		enabled          int
		failing, prevEnd sql.NullInt64
		created, updated int64
	)
	if err := row.Scan(&r.ID, &r.URL, &r.Description, &types, &enabled, &r.DisabledReason, &failing, &r.Secret,
		&r.PreviousSecret, &prevEnd, &created, &updated, &r.Version); err != nil {
		return r, err //nolint:wrapcheck // the caller names it
	}
	if err := json.Unmarshal([]byte(types), &r.EventTypes); err != nil {
		return r, fmt.Errorf("event types of %s: %w", r.ID, err)
	}
	r.Enabled, r.FailingSince, r.PreviousUntil = enabled == 1, fromMS(failing), fromMS(prevEnd)
	r.CreatedAt, r.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	r.SRN = kernel.SubscriptionSRN(r.ID)
	return r, nil
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateSubscription stores a new subscription at version 1.
func (s *Store) CreateSubscription(ctx context.Context, r Record) error {
	types, _ := json.Marshal(r.EventTypes)
	_, err := s.db.Exec(ctx, "INSERT INTO event_subscriptions ("+subColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)",
		r.ID, r.URL, r.Description, string(types), flag(r.Enabled), r.DisabledReason, nullMS(r.FailingSince), r.Secret,
		r.PreviousSecret, nullMS(r.PreviousUntil), ms(r.CreatedAt), ms(r.UpdatedAt))
	return wrap("create subscription", err)
}

// Subscription is one subscription.
func (s *Store) Subscription(ctx context.Context, id string) (Record, error) {
	r, err := scanSub(s.db.QueryRow(ctx, "SELECT "+subColumns+" FROM event_subscriptions WHERE id = ?", id))
	return r, wrap("read subscription", err)
}

// Subscriptions are every subscription, oldest first; with enabledOnly,
// those sending.
func (s *Store) Subscriptions(ctx context.Context, enabledOnly bool) ([]Record, error) {
	q := "SELECT " + subColumns + " FROM event_subscriptions "
	if enabledOnly {
		q += "WHERE enabled = 1 "
	}
	rows, err := s.db.Query(ctx, q+"ORDER BY created_at, id")
	if err != nil {
		return nil, wrap("read subscriptions", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Record{}
	for rows.Next() {
		r, err := scanSub(rows)
		if err != nil {
			return nil, wrap("read subscriptions", err)
		}
		out = append(out, r)
	}
	return out, wrap("read subscriptions", rows.Err())
}

// SaveSubscription writes r if it is still at basedOn, as basedOn+1.
func (s *Store) SaveSubscription(ctx context.Context, r Record, basedOn int) error {
	types, _ := json.Marshal(r.EventTypes)
	res, err := s.db.Exec(ctx, "UPDATE event_subscriptions SET url = ?, description = ?, event_types = ?, enabled = ?, "+
		"disabled_reason = ?, failing_since = ?, secret = ?, previous_secret = ?, previous_expires_at = ?, updated_at = ?, "+
		"version = version + 1 WHERE id = ? AND version = ?",
		r.URL, r.Description, string(types), flag(r.Enabled), r.DisabledReason, nullMS(r.FailingSince), r.Secret,
		r.PreviousSecret, nullMS(r.PreviousUntil), ms(r.UpdatedAt), r.ID, basedOn)
	if err != nil {
		return wrap("save subscription", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Subscription(ctx, r.ID); err != nil {
			return err
		}
		return kernel.ErrStale
	}
	return nil
}

// DeleteSubscription deletes a subscription and its deliveries.
func (s *Store) DeleteSubscription(ctx context.Context, id string) error {
	res, err := s.db.Exec(ctx, "DELETE FROM event_subscriptions WHERE id = ?", id)
	if err != nil {
		return wrap("delete subscription", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return kernel.ErrNotFound
	}
	return nil
}

// SetFailing records since when a subscription's deliveries have all
// failed; nil after one succeeds.
func (s *Store) SetFailing(ctx context.Context, id string, since *time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE event_subscriptions SET failing_since = ? WHERE id = ?", nullMS(since), id)
	return wrap("record failing", err)
}

// DeliveryRecord is a delivery as stored.
type DeliveryRecord struct {
	api.Delivery
	SubscriptionID string
	Body           []byte
	WindowFrom     time.Time
}

// AddDelivery queues an event for a subscription; false when it already
// was, which a relay handing the event on twice does.
func (s *Store) AddDelivery(ctx context.Context, d DeliveryRecord) (bool, error) {
	res, err := s.db.Exec(ctx, "INSERT INTO event_deliveries (id, subscription_id, event_id, event_type, body, status, "+
		"attempts, created_at, window_from, next_at) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?) "+
		"ON CONFLICT (subscription_id, event_id) DO NOTHING",
		d.ID, d.SubscriptionID, d.EventID, d.EventType, string(d.Body), api.DeliveryPending, ms(d.CreatedAt),
		ms(d.WindowFrom), nullMS(d.NextAttemptAt))
	if err != nil {
		return false, wrap("queue delivery", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

const deliveryColumns = "id, subscription_id, event_id, event_type, body, status, attempts, created_at, window_from, next_at"

func scanDelivery(row interface{ Scan(...any) error }) (DeliveryRecord, error) {
	var (
		d              DeliveryRecord
		body           string
		created, start int64
		next           sql.NullInt64
	)
	if err := row.Scan(&d.ID, &d.SubscriptionID, &d.EventID, &d.EventType, &body, &d.Status, &d.Attempts,
		&created, &start, &next); err != nil {
		return d, err //nolint:wrapcheck // the caller names it
	}
	d.Body, d.CreatedAt, d.WindowFrom, d.NextAttemptAt = []byte(body), time.UnixMilli(created).UTC(),
		time.UnixMilli(start).UTC(), fromMS(next)
	d.AttemptLog = []api.Attempt{}
	return d, nil
}

func (s *Store) deliveries(ctx context.Context, q string, args ...any) ([]DeliveryRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT "+deliveryColumns+" FROM event_deliveries "+q, args...)
	if err != nil {
		return nil, wrap("read deliveries", err)
	}
	defer func() { _ = rows.Close() }()
	out := []DeliveryRecord{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, wrap("read deliveries", err)
		}
		out = append(out, d)
	}
	return out, wrap("read deliveries", rows.Err())
}

// Due are up to limit deliveries to enabled subscriptions whose next
// attempt is due at now, earliest first.
func (s *Store) Due(ctx context.Context, now time.Time, limit int) ([]DeliveryRecord, error) {
	return s.deliveries(ctx, "WHERE next_at IS NOT NULL AND next_at <= ? AND subscription_id IN "+
		"(SELECT id FROM event_subscriptions WHERE enabled = 1) ORDER BY next_at LIMIT ?", ms(now), limit)
}

// Claim takes a due delivery for lease, so another server's sender skips
// it meanwhile; false when someone else took it first.
func (s *Store) Claim(ctx context.Context, d DeliveryRecord, until time.Time) (bool, error) {
	res, err := s.db.Exec(ctx, "UPDATE event_deliveries SET next_at = ? WHERE id = ? AND next_at = ?",
		ms(until), d.ID, nullMS(d.NextAttemptAt))
	if err != nil {
		return false, wrap("claim delivery", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Attempted records attempt n and the delivery's new status and next
// attempt (nil for none).
func (s *Store) Attempted(ctx context.Context, id string, n int, a api.Attempt, status string, next *time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		var code any
		if a.Status != nil {
			code = *a.Status
		}
		if _, err := s.db.Exec(ctx, "INSERT INTO event_attempts (delivery_id, n, at, status, latency_ms, error) "+
			"VALUES (?, ?, ?, ?, ?, ?)", id, n, ms(a.At), code, a.LatencyMS, a.Error); err != nil {
			return wrap("record attempt", err)
		}
		_, err := s.db.Exec(ctx, "UPDATE event_deliveries SET status = ?, attempts = ?, next_at = ? WHERE id = ?",
			status, n, nullMS(next), id)
		return wrap("record attempt", err)
	})
}

// maxListed is how many of a subscription's deliveries the log shows.
const maxListed = 100

// Deliveries are a subscription's latest deliveries, newest first, with
// their attempts.
func (s *Store) Deliveries(ctx context.Context, subscriptionID string) ([]DeliveryRecord, error) {
	ds, err := s.deliveries(ctx, "WHERE subscription_id = ? ORDER BY created_at DESC, id DESC LIMIT ?",
		subscriptionID, maxListed)
	if err != nil {
		return nil, err
	}
	for i := range ds {
		if ds[i].AttemptLog, err = s.attempts(ctx, ds[i].ID); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

// Delivery is one of a subscription's deliveries, with its attempts.
func (s *Store) Delivery(ctx context.Context, subscriptionID, id string) (DeliveryRecord, error) {
	d, err := scanDelivery(s.db.QueryRow(ctx, "SELECT "+deliveryColumns+" FROM event_deliveries "+
		"WHERE subscription_id = ? AND id = ?", subscriptionID, id))
	if err != nil {
		return d, wrap("read delivery", err)
	}
	d.AttemptLog, err = s.attempts(ctx, id)
	return d, err
}

func (s *Store) attempts(ctx context.Context, id string) ([]api.Attempt, error) {
	rows, err := s.db.Query(ctx, "SELECT at, status, latency_ms, error FROM event_attempts WHERE delivery_id = ? ORDER BY n", id)
	if err != nil {
		return nil, wrap("read attempts", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.Attempt{}
	for rows.Next() {
		var (
			a    api.Attempt
			at   int64
			code sql.NullInt64
		)
		if err := rows.Scan(&at, &code, &a.LatencyMS, &a.Error); err != nil {
			return nil, wrap("read attempts", err)
		}
		a.At = time.UnixMilli(at).UTC()
		if code.Valid {
			c := int(code.Int64)
			a.Status = &c
		}
		out = append(out, a)
	}
	return out, wrap("read attempts", rows.Err())
}

// Redeliver makes a delivery due at now, opening a new retry window.
func (s *Store) Redeliver(ctx context.Context, subscriptionID, id string, now time.Time) error {
	res, err := s.db.Exec(ctx, "UPDATE event_deliveries SET status = CASE WHEN attempts = 0 THEN CAST(? AS TEXT) ELSE CAST(? AS TEXT) END, "+
		"next_at = ?, window_from = ? WHERE subscription_id = ? AND id = ?",
		api.DeliveryPending, api.DeliveryRetrying, ms(now), ms(now), subscriptionID, id)
	if err != nil {
		return wrap("redeliver", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return kernel.ErrNotFound
	}
	return nil
}
