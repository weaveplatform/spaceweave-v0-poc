// Package outbox keeps every event in an events table and hands each on to
// whoever subscribed.
//
// A module publishes from inside the database transaction that makes its
// change (sqldb carries the transaction in the context), so an event
// exists if and only if its change committed: the transactional outbox.
// A module whose records are not in this database (places and floor plans
// keep files) publishes straight after its write instead, and an event can
// then be lost if the server stops between the two; see Publisher.
//
// The Relay reads the events not yet dispatched, in order, and gives each
// to every Handler. Delivery is at least once: a handler that fails gets
// the event again later, and so may the others. Handlers must not rely on
// order either: a retried event arrives after later ones.
package outbox

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

//go:embed migrations
var migrations embed.FS

// Module is the outbox's name among the database's migrations.
const Module = "outbox"

// Migrations are the outbox's table.
func Migrations() sqldb.Migrations {
	sub, _ := fs.Sub(migrations, "migrations")
	return sqldb.Migrations{Module: Module, FS: sub}
}

// Store reads and writes the events table.
type Store struct{ db *sqldb.DB }

// NewStore is the outbox on db, which has its migrations applied.
func NewStore(db *sqldb.DB) *Store { return &Store{db: db} }

// DB is the database the outbox is in: a module whose changes are in the
// same one publishes inside its transactions.
func (s *Store) DB() *sqldb.DB { return s.db }

// Append writes events, in ctx's transaction when it has one, and sets
// their Sequence.
func (s *Store) Append(ctx context.Context, events []kernel.Event) error {
	return s.db.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // the steps' own errors
		for i := range events {
			e := &events[i]
			err := s.db.QueryRow(ctx, "INSERT INTO events (id, type, source, subject, time, actor, request_id, "+
				"auth_method, source_ip, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING sequence",
				e.ID, e.Type, e.Source, string(e.Subject), e.Time.UnixMilli(), e.Actor, e.RequestID,
				e.AuthMethod, e.SourceIP, string(e.Data)).Scan(&e.Sequence)
			if err != nil {
				return fmt.Errorf("append event: %w", s.db.Classify(err))
			}
		}
		return nil
	})
}

const columns = "sequence, id, type, source, subject, time, actor, request_id, auth_method, source_ip, data"

func scan(row interface{ Scan(...any) error }) (kernel.Event, error) {
	var (
		e       kernel.Event
		subject string
		at      int64
		data    string
	)
	if err := row.Scan(&e.Sequence, &e.ID, &e.Type, &e.Source, &subject, &at, &e.Actor, &e.RequestID,
		&e.AuthMethod, &e.SourceIP, &data); err != nil {
		return e, err //nolint:wrapcheck // the caller names it
	}
	e.SpecVersion, e.DataContentType = kernel.SpecVersion, "application/json"
	e.Subject, e.Time, e.Data = kernel.SRN(subject), time.UnixMilli(at).UTC(), json.RawMessage(data)
	return e, nil
}

func (s *Store) list(ctx context.Context, query string, args ...any) ([]kernel.Event, error) {
	rows, err := s.db.Query(ctx, "SELECT "+columns+" FROM events "+query, args...)
	if err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []kernel.Event{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("read events: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	return out, nil
}

// Get is the event with id.
func (s *Store) Get(ctx context.Context, id string) (kernel.Event, error) {
	e, err := scan(s.db.QueryRow(ctx, "SELECT "+columns+" FROM events WHERE id = ?", id))
	if err != nil {
		return e, fmt.Errorf("read event %s: %w", id, notFound(err))
	}
	return e, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return kernel.ErrNotFound
	}
	return err
}

// Filter picks events for the audit log.
type Filter struct {
	// Type is an exact type, or a prefix of one: spaceweave.identity
	// matches every identity event, spaceweave.identity.group every
	// group's. A trailing "." or "*" is ignored.
	Type string
	// Actor is an exact actor reference.
	Actor string
	// Subject is the start of the subject's SRN.
	Subject string
	// Since and Until bound the time, Until exclusive; zero is unbounded.
	Since, Until time.Time
	// Before is a cursor: only events earlier in sequence; 0 is none.
	Before int64
	Limit  int
}

// Query is the events f picks, newest first, and the cursor of the next
// page, 0 on the last.
func (s *Store) Query(ctx context.Context, f Filter) ([]kernel.Event, int64, error) {
	var (
		where []string
		args  []any
	)
	// substr rather than LIKE: event types are full of underscores, which
	// LIKE reads as wildcards, and both engines spell substr the same.
	if t := strings.TrimRight(f.Type, ".*"); t != "" {
		where = append(where, "(type = ? OR substr(type, 1, ?) = ?)")
		args = append(args, t, len(t)+1, t+".")
	}
	if f.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, f.Actor)
	}
	if f.Subject != "" {
		where = append(where, "substr(subject, 1, ?) = ?")
		args = append(args, len(f.Subject), f.Subject)
	}
	if !f.Since.IsZero() {
		where = append(where, "time >= ?")
		args = append(args, f.Since.UnixMilli())
	}
	if !f.Until.IsZero() {
		where = append(where, "time < ?")
		args = append(args, f.Until.UnixMilli())
	}
	if f.Before > 0 {
		where = append(where, "sequence < ?")
		args = append(args, f.Before)
	}
	q := ""
	if len(where) > 0 {
		q = "WHERE " + strings.Join(where, " AND ") + " "
	}
	limit := kernel.Clamp(f.Limit, 50, 200)
	out, err := s.list(ctx, q+"ORDER BY sequence DESC LIMIT ?", append(args, limit+1)...)
	if err != nil || len(out) <= limit {
		return out, 0, err
	}
	out = out[:limit]
	return out, out[limit-1].Sequence, nil
}

// Cursor is a page cursor as the API writes it; ParseCursor reads one.
func Cursor(next int64) string { return strconv.FormatInt(next, 10) }

// ErrCursor is a cursor this server didn't write.
var ErrCursor = errors.New("cursor")

// ParseCursor reads a cursor; "" is the first page.
func ParseCursor(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%w: %q is not a page cursor", ErrCursor, s)
	}
	return n, nil
}

// pending are up to limit events due for dispatch, in order.
func (s *Store) pending(ctx context.Context, now time.Time, limit int) ([]kernel.Event, error) {
	return s.list(ctx, "WHERE dispatched_at IS NULL AND relay_after <= ? ORDER BY sequence LIMIT ?", now.UnixMilli(), limit)
}

func (s *Store) dispatched(ctx context.Context, seq int64, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE events SET dispatched_at = ?, relay_attempts = relay_attempts + 1 WHERE sequence = ?",
		now.UnixMilli(), seq)
	if err != nil {
		return fmt.Errorf("mark event dispatched: %w", err)
	}
	return nil
}

// failed records a dispatch attempt that a handler failed, and when to
// try again: twice as long after each, from a second up to an hour.
func (s *Store) failed(ctx context.Context, seq int64, now time.Time) error {
	var n int
	if err := s.db.QueryRow(ctx, "SELECT relay_attempts FROM events WHERE sequence = ?", seq).Scan(&n); err != nil {
		return fmt.Errorf("read dispatch attempts: %w", err)
	}
	after := now.Add(RelayBackoff(n + 1))
	_, err := s.db.Exec(ctx, "UPDATE events SET relay_attempts = ?, relay_after = ? WHERE sequence = ?",
		n+1, after.UnixMilli(), seq)
	if err != nil {
		return fmt.Errorf("record dispatch attempt: %w", err)
	}
	return nil
}

// RelayBackoff is how long the relay waits before giving an event its
// handlers again after attempt n failed.
func RelayBackoff(n int) time.Duration {
	if n > 12 {
		return time.Hour
	}
	return min(time.Second<<max(n-1, 0), time.Hour)
}

// Publisher stamps drafts with an id, the time and who, and appends them.
//
// Inside a transaction on the outbox's database (sqldb.DB.Tx), the events
// are written in it and commit or roll back with the change. Outside one
// each is committed on its own: what a module without tables in this
// database must do, straight after its own durable write.
type Publisher struct {
	store  *Store
	now    func() time.Time
	random io.Reader
	wake   func()
}

var _ kernel.Publisher = (*Publisher)(nil)

// NewPublisher publishes to s. now and random default to the clock and
// crypto/rand; wake, when set, is called after each publish, to nudge the
// relay.
func NewPublisher(s *Store, now func() time.Time, random io.Reader, wake func()) *Publisher {
	if now == nil {
		now = time.Now
	}
	if random == nil {
		random = rand.Reader
	}
	return &Publisher{store: s, now: now, random: random, wake: wake}
}

// ErrDraft is a draft without a type or source, or whose data can't be
// encoded: a bug in the module publishing it.
var ErrDraft = errors.New("event draft")

// Publish records drafts.
func (p *Publisher) Publish(ctx context.Context, drafts ...kernel.Draft) error {
	if len(drafts) == 0 {
		return nil
	}
	req := kernel.RequestFrom(ctx)
	actor, method := kernel.ActorSystem, kernel.AuthSystem
	if who, ok := kernel.PrincipalFrom(ctx); ok {
		actor, method = who.Ref(), who.AuthMethod()
	}
	events := make([]kernel.Event, len(drafts))
	for i, d := range drafts {
		if d.Type == "" || d.Source == "" {
			return fmt.Errorf("%w: %+v has no type or source", ErrDraft, d)
		}
		data, err := json.Marshal(d.Data)
		if err != nil {
			return fmt.Errorf("%w: %s: %w", ErrDraft, d.Type, err)
		}
		at := p.now().UTC().Truncate(time.Millisecond)
		id := d.ID
		if id == "" {
			if id, err = NewID(at, p.random); err != nil {
				return err
			}
		}
		e := kernel.Event{
			SpecVersion: kernel.SpecVersion, ID: id, Source: d.Source, Type: d.Type, Subject: d.Subject, Time: at,
			DataContentType: "application/json", Actor: actor, AuthMethod: method,
			RequestID: req.ID, SourceIP: req.SourceIP, Data: data,
		}
		if d.Actor != "" {
			e.Actor = d.Actor
		}
		if d.AuthMethod != "" {
			e.AuthMethod = d.AuthMethod
		}
		events[i] = e
	}
	if err := p.store.Append(ctx, events); err != nil {
		return err
	}
	if p.wake != nil {
		p.wake()
	}
	return nil
}

// NewID is a UUIDv7 (RFC 9562) for an event at t: 48 bits of Unix
// milliseconds, then random bits, so ids sort in time order.
func NewID(t time.Time, random io.Reader) (string, error) {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(t.UnixMilli())<<16) //nolint:gosec // a time after 1970
	if _, err := io.ReadFull(random, b[6:]); err != nil {
		return "", fmt.Errorf("event id: %w", err)
	}
	b[6] = 0x70 | b[6]&0x0f // version 7
	b[8] = 0x80 | b[8]&0x3f // the RFC's variant
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// Handler is an in-process subscriber to every event. Name says which in
// the log.
type Handler struct {
	Name   string
	Handle func(ctx context.Context, e kernel.Event) error
}

// Relay hands each committed event to the handlers.
type Relay struct {
	store    *Store
	handlers []Handler
	now      func() time.Time
	log      *slog.Logger
	every    time.Duration
	wake     chan struct{}
}

// NewRelay relays s's events to handlers, looking every interval and
// whenever woken.
func NewRelay(s *Store, every time.Duration, now func() time.Time, log *slog.Logger, handlers ...Handler) *Relay {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Relay{store: s, handlers: handlers, now: now, log: log, every: every, wake: make(chan struct{}, 1)}
}

// Wake makes the relay look now. It never blocks: one wake-up pending is
// as good as many.
func (r *Relay) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// batch is how many events one pass reads.
const batch = 100

// Pump dispatches the events due now and says how many it read.
func (r *Relay) Pump(ctx context.Context) (int, error) {
	events, err := r.store.pending(ctx, r.now(), batch)
	if err != nil {
		return 0, err
	}
	for _, e := range events {
		failed := false
		for _, h := range r.handlers {
			if err := h.Handle(ctx, e); err != nil {
				r.log.Warn("event handler failed; it will get the event again", "handler", h.Name, "event", e.ID,
					"type", e.Type, "err", err)
				failed = true
			}
		}
		if failed {
			err = r.store.failed(ctx, e.Sequence, r.now())
		} else {
			err = r.store.dispatched(ctx, e.Sequence, r.now())
		}
		if err != nil {
			return 0, err
		}
	}
	return len(events), nil
}

// Run pumps until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(r.every)
	defer t.Stop()
	for {
		n, err := r.Pump(ctx)
		if err != nil && ctx.Err() == nil {
			r.log.Warn("event relay", "err", err)
		}
		if n == batch && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.wake:
		}
	}
}
