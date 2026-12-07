// Package events is the Events module: the audit log, which is a query
// over the outbox every module publishes to; the event catalogue; and
// event subscriptions, which send matching events to a URL, signed, with
// retries, a log of every attempt, and redelivery.
//
// It is one reader of the events among others: an in-process handler the
// outbox's relay gives each event to, which queues a delivery for each
// subscription the event matches. A sender then makes the deliveries.
package events

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/events/core"
	"github.com/weaveplatform/spaceweave/internal/events/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
)

// Deps are what the module is built from.
type Deps struct {
	Store *store.Store
	// Outbox is read for the audit log; Publisher writes to it. Both must
	// be on Store's database, so a subscription's change and its event
	// commit together.
	Outbox    *outbox.Store
	Publisher kernel.Publisher
	Catalogue *kernel.EventCatalogue
	// Directories name what events refer to, each module's own.
	Directories []api.Directory
	// Client makes deliveries; it must not follow redirects.
	Client *http.Client
	Now    func() time.Time
	Random io.Reader
	Log    *slog.Logger
}

// Module implements api.Service.
type Module struct {
	st      *store.Store
	outbox  *outbox.Store
	events  kernel.Publisher
	cat     *kernel.EventCatalogue
	dirs    []api.Directory
	client  *http.Client
	now     func() time.Time
	random  io.Reader
	log     *slog.Logger
	wake    chan struct{}
	timeout time.Duration
}

var _ api.Service = (*Module)(nil)

// ErrDeps is New without a store, outbox, publisher or catalogue.
var ErrDeps = errors.New("events: a store, the outbox, a publisher and the catalogue are required")

// New builds the module; it does no I/O.
func New(d Deps) (*Module, error) {
	if d.Store == nil || d.Outbox == nil || d.Publisher == nil || d.Catalogue == nil {
		return nil, ErrDeps
	}
	m := &Module{
		st: d.Store, outbox: d.Outbox, events: d.Publisher, cat: d.Catalogue, dirs: d.Directories,
		client: d.Client, now: d.Now, random: d.Random, log: d.Log, wake: make(chan struct{}, 1),
		timeout: 10 * time.Second,
	}
	if m.client == nil {
		m.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.random == nil {
		m.random = rand.Reader
	}
	if m.log == nil {
		m.log = slog.New(slog.DiscardHandler)
	}
	return m, nil
}

func (m *Module) clock() time.Time { return m.now().UTC().Truncate(time.Millisecond) }

func (m *Module) id(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := io.ReadFull(m.random, b); err != nil {
		return "", fmt.Errorf("id: %w", err)
	}
	return fmt.Sprintf("%s%x", prefix, b), nil
}

func invalid(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return &kernel.Invalid{Problems: problems}
}

// Events is a page of the audit log.
func (m *Module) Events(ctx context.Context, q api.Query) (api.Page, error) {
	if err := kernel.Check(ctx, kernel.ListEvents, kernel.EventLogSRN); err != nil {
		return api.Page{}, err //nolint:wrapcheck // the kernel's kind
	}
	before, err := outbox.ParseCursor(q.Cursor)
	if err != nil {
		return api.Page{}, invalid([]string{"the cursor is not one this server gave"})
	}
	evs, next, err := m.outbox.Query(ctx, outbox.Filter{
		Type: q.Type, Actor: q.Actor, Subject: q.Subject, Since: q.Since, Until: q.Until, Before: before, Limit: q.Limit,
	})
	if err != nil {
		return api.Page{}, err //nolint:wrapcheck // the outbox names it
	}
	n := m.names(ctx)
	out := api.Page{Events: make([]api.Item, len(evs))}
	for i, e := range evs {
		it := api.Item{Event: e, Summary: m.cat.Render(n, e), ActorName: n.Actor(e.Actor), Area: kernel.AreaOf(e.Type)}
		if e.Subject != "" {
			it.SubjectName = n.SRN(e.Subject)
		}
		if t, ok := m.cat.Lookup(e.Type); ok {
			it.Outcome = t.Outcome
		}
		out.Events[i] = it
	}
	if next > 0 {
		out.Next = outbox.Cursor(next)
	}
	return out, nil
}

// EventTypes is the catalogue.
func (m *Module) EventTypes(ctx context.Context) ([]kernel.EventType, error) {
	if err := kernel.Check(ctx, kernel.ListEventTypes, kernel.EventLogSRN); err != nil {
		return nil, err //nolint:wrapcheck // the kernel's kind
	}
	return m.cat.Types(), nil
}

func out(r store.Record) api.Subscription {
	s := r.Subscription
	s.SecretHint = core.Hint(r.Secret)
	if r.PreviousSecret != "" {
		s.PreviousSecretExpiresAt = r.PreviousUntil
	}
	return s
}

// Subscriptions lists every subscription.
func (m *Module) Subscriptions(ctx context.Context) ([]api.Subscription, error) {
	if err := kernel.Check(ctx, kernel.ListSubscriptions, kernel.SubscriptionSRN("*")); err != nil {
		return nil, err //nolint:wrapcheck // the kernel's kind
	}
	rs, err := m.st.Subscriptions(ctx, false)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	list := make([]api.Subscription, len(rs))
	for i, r := range rs {
		list[i] = out(r)
	}
	return list, nil
}

// Subscription is one.
func (m *Module) Subscription(ctx context.Context, id string) (api.Subscription, error) {
	if err := kernel.Check(ctx, kernel.GetSubscription, kernel.SubscriptionSRN(id)); err != nil {
		return api.Subscription{}, err //nolint:wrapcheck // the kernel's kind
	}
	r, err := m.st.Subscription(ctx, id)
	return out(r), err //nolint:wrapcheck // the store names it
}

func enabled(in api.SubscriptionInput) bool { return in.Enabled == nil || *in.Enabled }

// CreateSubscription starts sending matching events to a URL.
func (m *Module) CreateSubscription(ctx context.Context, in api.SubscriptionInput) (api.Issued, error) {
	if err := kernel.Check(ctx, kernel.CreateSubscription, kernel.SubscriptionSRN("*")); err != nil {
		return api.Issued{}, err //nolint:wrapcheck // the kernel's kind
	}
	if err := invalid(core.CheckSubscription(in, m.cat.Types())); err != nil {
		return api.Issued{}, err
	}
	id, err := m.id("sub_")
	if err != nil {
		return api.Issued{}, err
	}
	secret, err := core.NewSecret(m.random)
	if err != nil {
		return api.Issued{}, err //nolint:wrapcheck // names the random source
	}
	now := m.clock()
	r := store.Record{Subscription: api.Subscription{
		ID: id, SRN: kernel.SubscriptionSRN(id), URL: in.URL, Description: in.Description, EventTypes: in.EventTypes,
		Enabled: enabled(in), CreatedAt: now, UpdatedAt: now, Version: 1,
	}, Secret: secret}
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if err := m.st.CreateSubscription(ctx, r); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		e := r.Enabled
		return m.events.Publish(ctx, api.EventSubscriptionCreated.Draft(r.SRN, api.SubscriptionChanged{ //nolint:wrapcheck // the outbox names it
			Subscription: id, SubscriptionFields: api.SubscriptionFields{URL: &r.URL, EventTypes: &r.EventTypes, Enabled: &e},
		}))
	})
	return api.Issued{Subscription: out(r), Secret: secret}, err //nolint:wrapcheck // from the transaction's steps
}

// UpdateSubscription changes a subscription. Turning one on clears why
// Spaceweave turned it off, and its deliveries due meanwhile go out.
func (m *Module) UpdateSubscription(ctx context.Context, id string, basedOn int, in api.SubscriptionInput) (api.Subscription, error) {
	if err := kernel.Check(ctx, kernel.UpdateSubscription, kernel.SubscriptionSRN(id)); err != nil {
		return api.Subscription{}, err //nolint:wrapcheck // the kernel's kind
	}
	if err := invalid(core.CheckSubscription(in, m.cat.Types())); err != nil {
		return api.Subscription{}, err
	}
	var r store.Record
	err := m.st.Tx(ctx, func(ctx context.Context) error {
		var err error
		if r, err = m.st.Subscription(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if r.Version != basedOn {
			return kernel.ErrStale
		}
		d := api.SubscriptionChanged{Subscription: id, Previous: &api.SubscriptionFields{}}
		kernel.Changed(r.URL, in.URL, &d.URL, &d.Previous.URL)
		kernel.Changed(r.Description, in.Description, &d.Description, &d.Previous.Description)
		kernel.ChangedList(r.EventTypes, in.EventTypes, &d.EventTypes, &d.Previous.EventTypes)
		kernel.Changed(r.Enabled, enabled(in), &d.Enabled, &d.Previous.Enabled)
		r.URL, r.Description, r.EventTypes, r.UpdatedAt = in.URL, in.Description, in.EventTypes, m.clock()
		if enabled(in) && !r.Enabled {
			r.DisabledReason, r.FailingSince = "", nil
		}
		r.Enabled = enabled(in)
		if err := m.st.SaveSubscription(ctx, r, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		r.Version = basedOn + 1
		return m.events.Publish(ctx, api.EventSubscriptionUpdated.Draft(r.SRN, d)) //nolint:wrapcheck // the outbox names it
	})
	m.Wake()
	return out(r), err //nolint:wrapcheck // from the transaction's steps
}

// DeleteSubscription stops sending to a URL.
func (m *Module) DeleteSubscription(ctx context.Context, id string) error {
	if err := kernel.Check(ctx, kernel.DeleteSubscription, kernel.SubscriptionSRN(id)); err != nil {
		return err //nolint:wrapcheck // the kernel's kind
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		r, err := m.st.Subscription(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.DeleteSubscription(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.events.Publish(ctx, api.EventSubscriptionDeleted.Draft(r.SRN, api.SubscriptionChanged{ //nolint:wrapcheck // the outbox names it
			Subscription: id, SubscriptionFields: api.SubscriptionFields{URL: &r.URL},
		}))
	})
}

// RotateSecret makes a new signing secret; the old one goes on signing
// for core.SecretOverlap.
func (m *Module) RotateSecret(ctx context.Context, id string) (api.Issued, error) {
	if err := kernel.Check(ctx, kernel.RotateSubscriptionSecret, kernel.SubscriptionSRN(id)); err != nil {
		return api.Issued{}, err //nolint:wrapcheck // the kernel's kind
	}
	secret, err := core.NewSecret(m.random)
	if err != nil {
		return api.Issued{}, err //nolint:wrapcheck // names the random source
	}
	var r store.Record
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if r, err = m.st.Subscription(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		now := m.clock()
		until := now.Add(core.SecretOverlap)
		basedOn := r.Version
		r.PreviousSecret, r.PreviousUntil, r.Secret, r.UpdatedAt = r.Secret, &until, secret, now
		if err := m.st.SaveSubscription(ctx, r, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		r.Version = basedOn + 1
		return m.events.Publish(ctx, api.EventSecretRotated.Draft(r.SRN, api.SubscriptionEvent{Subscription: id})) //nolint:wrapcheck // the outbox names it
	})
	return api.Issued{Subscription: out(r), Secret: secret}, err //nolint:wrapcheck // from the transaction's steps
}

// Test publishes a test event, which only this subscription is sent.
func (m *Module) Test(ctx context.Context, id string) (string, error) {
	if err := kernel.Check(ctx, kernel.TestSubscription, kernel.SubscriptionSRN(id)); err != nil {
		return "", err //nolint:wrapcheck // the kernel's kind
	}
	if _, err := m.st.Subscription(ctx, id); err != nil {
		return "", err //nolint:wrapcheck // the store names it
	}
	eventID, err := outbox.NewID(m.clock(), m.random)
	if err != nil {
		return "", err //nolint:wrapcheck // names the random source
	}
	d := api.EventSubscriptionTested.Draft(kernel.SubscriptionSRN(id), api.SubscriptionEvent{Subscription: id})
	d.ID = eventID
	return eventID, m.events.Publish(ctx, d) //nolint:wrapcheck // the outbox names it
}

func deliveryOut(d store.DeliveryRecord) api.Delivery {
	out := d.Delivery
	if d.Status == api.DeliverySucceeded || d.Status == api.DeliveryFailed {
		out.NextAttemptAt = nil
	}
	return out
}

// Deliveries are a subscription's latest deliveries.
func (m *Module) Deliveries(ctx context.Context, id string) ([]api.Delivery, error) {
	if err := kernel.Check(ctx, kernel.ListDeliveries, kernel.SubscriptionSRN(id)); err != nil {
		return nil, err //nolint:wrapcheck // the kernel's kind
	}
	if _, err := m.st.Subscription(ctx, id); err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	ds, err := m.st.Deliveries(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	list := make([]api.Delivery, len(ds))
	for i, d := range ds {
		list[i] = deliveryOut(d)
	}
	return list, nil
}

// Redeliver sends a delivery again now.
func (m *Module) Redeliver(ctx context.Context, subscriptionID, deliveryID string) (api.Delivery, error) {
	if err := kernel.Check(ctx, kernel.RedeliverEvent, kernel.SubscriptionSRN(subscriptionID)); err != nil {
		return api.Delivery{}, err //nolint:wrapcheck // the kernel's kind
	}
	if err := m.st.Redeliver(ctx, subscriptionID, deliveryID, m.clock()); err != nil {
		return api.Delivery{}, err //nolint:wrapcheck // the store names it
	}
	m.Wake()
	d, err := m.st.Delivery(ctx, subscriptionID, deliveryID)
	return deliveryOut(d), err //nolint:wrapcheck // the store names it
}

// Handler is the module as one of the outbox relay's readers: it queues
// a delivery of each event for every enabled subscription it matches.
// A test event goes only to the subscription it tests.
func (m *Module) Handler() outbox.Handler {
	return outbox.Handler{Name: "event subscriptions", Handle: m.queue}
}

func (m *Module) queue(ctx context.Context, e kernel.Event) error {
	subs, err := m.st.Subscriptions(ctx, true)
	if err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	body, err := api.Body(e)
	if err != nil {
		return err //nolint:wrapcheck // an event always encodes
	}
	queued := false
	for _, s := range subs {
		if e.Type == api.EventSubscriptionTested.Type {
			if e.Subject != s.SRN {
				continue
			}
		} else if !core.Matches(s.EventTypes, e.Type) {
			continue
		}
		id, err := m.id("dlv_")
		if err != nil {
			return err
		}
		now := m.clock()
		added, err := m.st.AddDelivery(ctx, store.DeliveryRecord{
			Delivery: api.Delivery{
				ID: id, EventID: e.ID, EventType: e.Type, Status: api.DeliveryPending, CreatedAt: now, NextAttemptAt: &now,
			},
			SubscriptionID: s.ID, Body: body, WindowFrom: now,
		})
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		queued = queued || added
	}
	if queued {
		m.Wake()
	}
	return nil
}

// Wake makes the sender look now.
func (m *Module) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// sendBatch is how many deliveries one pass makes, side by side.
const sendBatch = 20

// lease is how long a claimed delivery is left to the server sending it.
const lease = time.Minute

// Send makes the deliveries due now and says how many.
func (m *Module) Send(ctx context.Context) (int, error) {
	due, err := m.st.Due(ctx, m.clock(), sendBatch)
	if err != nil {
		return 0, err //nolint:wrapcheck // the store names it
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		sent int
	)
	for _, d := range due {
		ok, err := m.st.Claim(ctx, d, m.clock().Add(lease))
		if err != nil || !ok {
			if err != nil {
				errs = append(errs, err)
			}
			continue
		}
		sent++
		wg.Go(func() {
			if err := m.deliver(ctx, d); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return sent, errors.Join(errs...)
}

// deliver makes one attempt and records it.
func (m *Module) deliver(ctx context.Context, d store.DeliveryRecord) error {
	s, err := m.st.Subscription(ctx, d.SubscriptionID)
	if err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	start := m.now()
	a := api.Attempt{At: start.UTC().Truncate(time.Millisecond)}
	status, err := m.post(ctx, s, d)
	a.LatencyMS = int(m.now().Sub(start).Milliseconds())
	if status != 0 {
		a.Status = &status
	}
	n := d.Attempts + 1
	if err == nil {
		if err := m.st.Attempted(ctx, d.ID, n, a, api.DeliverySucceeded, nil); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if s.FailingSince != nil {
			return m.st.SetFailing(ctx, s.ID, nil) //nolint:wrapcheck // the store names it
		}
		return nil
	}
	a.Error = err.Error()
	now := m.clock()
	next, again := core.NextAttempt(d.WindowFrom, now, n)
	status2, nextAt := api.DeliveryRetrying, &next
	if !again {
		status2, nextAt = api.DeliveryFailed, nil
	}
	if err := m.st.Attempted(ctx, d.ID, n, a, status2, nextAt); err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	return m.failing(ctx, s, now)
}

// failing notes that a subscription's delivery failed, and turns it off
// once every delivery has failed for core.FailingFor, recording that as
// an event of its own.
func (m *Module) failing(ctx context.Context, s store.Record, now time.Time) error {
	if s.FailingSince == nil {
		return m.st.SetFailing(ctx, s.ID, &now) //nolint:wrapcheck // the store names it
	}
	if now.Sub(*s.FailingSince) < core.FailingFor || !s.Enabled {
		return nil
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		r, err := m.st.Subscription(ctx, s.ID)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		basedOn := r.Version
		r.Enabled, r.DisabledReason, r.UpdatedAt = false, api.DisabledFailing, now
		if err := m.st.SaveSubscription(ctx, r, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		d := api.EventSubscriptionDisabled.Draft(r.SRN, api.SubscriptionDisabled{
			Subscription: r.ID, Reason: api.DisabledFailing, FailingSince: *s.FailingSince,
		})
		d.Actor, d.AuthMethod = kernel.ActorSystem, kernel.AuthSystem
		return m.events.Publish(ctx, d) //nolint:wrapcheck // the outbox names it
	})
}

// maxError is how much of a receiver's answer an attempt keeps.
const maxError = 300

// post sends d to s and answers with the receiver's status; err is nil
// only for a 2xx.
func (m *Module) post(ctx context.Context, s store.Record, d store.DeliveryRecord) (int, error) {
	at := m.now()
	headers, err := core.Headers(core.Signers(s.Secret, s.PreviousSecret, s.PreviousUntil, at), d.EventID, at, d.Body)
	if err != nil {
		return 0, err //nolint:wrapcheck // names the secret's problem
	}
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(d.Body))
	if err != nil {
		return 0, fmt.Errorf("the URL can't be reached: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Spaceweave-Events/1")
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("couldn't reach the receiver: %w", unwrapURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return resp.StatusCode, nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxError))
	msg := strings.TrimSpace(string(b))
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return resp.StatusCode, fmt.Errorf("the receiver answered %d: %s", resp.StatusCode, msg) //nolint:err113 // the receiver's own words
}

// unwrapURL drops the URL net/http puts in front of a transport error;
// the delivery log shows the subscription's URL already.
func unwrapURL(err error) error {
	var u interface{ Unwrap() error }
	if errors.As(err, &u) && strings.HasPrefix(err.Error(), "Post ") {
		return u.Unwrap() //nolint:wrapcheck // the transport's own words, without the URL
	}
	return err
}

// Run sends deliveries, looking every interval and whenever woken, until
// ctx ends.
func (m *Module) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		n, err := m.Send(ctx)
		if err != nil && ctx.Err() == nil {
			m.log.Warn("event deliveries", "err", err)
		}
		if n == sendBatch {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
	}
}

// Name adds directories that name what events refer to; serve calls it
// once the modules they read are open.
func (m *Module) Name(directories ...api.Directory) { m.dirs = append(m.dirs, directories...) }
