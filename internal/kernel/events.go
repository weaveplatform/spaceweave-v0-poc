package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SpecVersion is the envelope's version. The attribute names follow
// CloudEvents 1.0, so a receiver's existing tooling reads the envelope.
const SpecVersion = "1.0"

// Event is one thing that happened: a change that committed, or a refused
// request. It names ids, never people's names, which are looked up when
// the event is read, so renaming someone renames them everywhere and no
// event copies a name.
type Event struct {
	SpecVersion string `json:"specversion"`
	// ID is a UUIDv7: unique, and in time order when sorted.
	ID string `json:"id"`
	// Sequence is the event's position in the outbox, increasing. Two
	// events of one transaction are next to each other.
	Sequence        int64     `json:"sequence"`
	Source          string    `json:"source"`
	Type            string    `json:"type"`
	Subject         SRN       `json:"subject,omitempty"`
	Time            time.Time `json:"time"`
	DataContentType string    `json:"datacontenttype"`
	// Actor is who did it: user/<id>, token/<id>, sso/<provider> or system.
	Actor string `json:"actor"`
	// RequestID is the request the event came from, and so also what
	// correlates every event of one request.
	RequestID  string          `json:"requestid,omitempty"`
	AuthMethod string          `json:"authmethod,omitempty"`
	SourceIP   string          `json:"sourceip,omitempty"`
	Data       json.RawMessage `json:"data"`
}

// Actors that aren't a principal.
const (
	ActorSystem = "system"
	// AuthSystem is the sign-in method of what the server does itself.
	AuthSystem = "system"
)

// Draft is an event before the outbox stamps its id, time and who.
type Draft struct {
	// ID, when set, is the event's id instead of a new one, for a caller
	// that answers with it.
	ID      string
	Type    string
	Source  string
	Subject SRN
	Data    any
	// Actor and AuthMethod, when set, replace the context's principal: a
	// sign-in happens before there is one.
	Actor, AuthMethod string
}

// Publisher records events. Called inside a database transaction on the
// outbox's database, the event is written in that transaction, so it
// exists if and only if the change commits.
type Publisher interface {
	Publish(ctx context.Context, drafts ...Draft) error
}

// Discard is a Publisher that records nothing, for a module built without
// events (a command, a test).
var Discard Publisher = discard{}

type discard struct{}

func (discard) Publish(context.Context, ...Draft) error { return nil }

// Request is what the HTTP edge knows about a request, for its events.
type Request struct {
	ID       string
	SourceIP string
}

type requestKey struct{}

// WithRequest is ctx carrying r.
func WithRequest(ctx context.Context, r Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}

// RequestFrom is the request ctx carries; empty outside one.
func RequestFrom(ctx context.Context) Request {
	r, _ := ctx.Value(requestKey{}).(Request)
	return r
}

// Ref is p as an event's actor: user/<id> for a person, whatever they
// signed in with, token/<id> for an application.
func (p Principal) Ref() string {
	switch p.Kind {
	case KindUser:
		return "user/" + p.ID
	case KindApplication:
		return "token/" + p.ID
	}
	return string(KindAnonymous)
}

// AuthMethod is how p proved who it is, in an event's words.
func (p Principal) AuthMethod() string {
	switch {
	case p.Via == ViaToken && p.Kind == KindApplication:
		return "application-token"
	case p.Via == ViaToken:
		return "personal-token"
	case p.Via == ViaSession:
		return "session"
	}
	return string(ViaAnonymous)
}

// Outcome of an event type that records something refused.
const OutcomeRefused = "refused"

// Names resolves what events refer to into display names when they are
// read. Each returns the reference itself when it knows no name.
type Names interface {
	// Ref names kind/id: user/usr_1, group/editors, site/lon.
	Ref(kind, id string) string
	// SRN names the resource s.
	SRN(s SRN) string
	// Actor names an event's actor.
	Actor(ref string) string
}

// EventType is one entry of the event catalogue.
type EventType struct {
	Type        string `json:"type"`
	Area        string `json:"area"`
	Version     int    `json:"version"`
	Description string `json:"description"`
	// Outcome is OutcomeRefused for an event recording something refused.
	Outcome string `json:"outcome,omitempty"`

	render func(Names, Event) (string, error)
}

// Source is the event source of the type's area: /identity, /places.
func (t EventType) Source() string { return "/" + t.Area }

// Render is e as a sentence in product terms.
func (t EventType) Render(n Names, e Event) string {
	if t.render == nil {
		return e.Type
	}
	s, err := t.render(n, e)
	if err != nil {
		return n.Actor(e.Actor) + ": " + t.Description
	}
	return s
}

// EventDef is an event type whose data is T.
type EventDef[T any] struct{ EventType }

var (
	part     = regexp.MustCompile(`^[a-z][a-z_]*$`)
	typeName = regexp.MustCompile(`^spaceweave\.[a-z][a-z_]*\.[a-z][a-z_]*\.[a-z][a-z_]*\.v[1-9][0-9]*$`)
)

// DefineEvent is the event type spaceweave.<area>.<object>.<verb>.v<version>,
// whose data is a T and which render says as a sentence. verb is past
// tense: member_removed, approved. It panics on a malformed name: the
// catalogue is code, and a bad entry is a bug found at start-up.
func DefineEvent[T any](area, object, verb string, version int, description string,
	render func(n Names, e Event, data T) string,
) EventDef[T] {
	for _, p := range []string{area, object, verb} {
		if !part.MatchString(p) {
			panic("event type part " + strconv.Quote(p))
		}
	}
	if version < 1 {
		panic("event type version")
	}
	t := EventType{
		Type: "spaceweave." + area + "." + object + "." + verb + ".v" + strconv.Itoa(version),
		Area: area, Version: version, Description: description,
	}
	t.render = func(n Names, e Event) (string, error) {
		var d T
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return "", fmt.Errorf("%s data: %w", t.Type, err)
		}
		return render(n, e, d), nil
	}
	return EventDef[T]{t}
}

// Refusal marks the type as recording something refused.
func (d EventDef[T]) Refusal() EventDef[T] {
	d.Outcome = OutcomeRefused
	return d
}

// Draft is an event of this type about subject.
func (d EventDef[T]) Draft(subject SRN, data T) Draft {
	return Draft{Type: d.Type, Source: d.Source(), Subject: subject, Data: data}
}

// ErrEventCatalogue is a catalogue with a type listed twice.
var ErrEventCatalogue = errors.New("event catalogue")

// EventCatalogue is every event type, in the order the modules list them.
type EventCatalogue struct {
	types  []EventType
	byType map[string]int
}

// NewEventCatalogue joins the modules' event types.
func NewEventCatalogue(sets ...[]EventType) (*EventCatalogue, error) {
	c := &EventCatalogue{byType: map[string]int{}}
	for _, set := range sets {
		for _, t := range set {
			if !typeName.MatchString(t.Type) {
				return nil, fmt.Errorf("%w: %q is not spaceweave.<area>.<object>.<verb>.v<N>", ErrEventCatalogue, t.Type)
			}
			if _, dup := c.byType[t.Type]; dup {
				return nil, fmt.Errorf("%w: %s is listed twice", ErrEventCatalogue, t.Type)
			}
			c.byType[t.Type] = len(c.types)
			c.types = append(c.types, t)
		}
	}
	return c, nil
}

// Types are the catalogue's entries.
func (c *EventCatalogue) Types() []EventType { return slices.Clone(c.types) }

// Lookup is the entry for type t.
func (c *EventCatalogue) Lookup(t string) (EventType, bool) {
	i, ok := c.byType[t]
	if !ok {
		return EventType{}, false
	}
	return c.types[i], true
}

// Render is e as a sentence; an event of a type the catalogue no longer
// lists is shown by its type.
func (c *EventCatalogue) Render(n Names, e Event) string {
	t, ok := c.Lookup(e.Type)
	if !ok {
		return n.Actor(e.Actor) + ": " + e.Type
	}
	return t.Render(n, e)
}

// AreaOf is the area part of an event type.
func AreaOf(eventType string) string {
	parts := strings.Split(eventType, ".")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// Refusals is an Authorizer that records what it refuses. Check and
// Identity's own routes report each refused request to it; filtering a
// list is not a refusal and is never reported.
type Refusals interface {
	Refused(ctx context.Context, a Action, resource SRN, d Decision)
}

// Check is nil when ctx's principal may take a on resource, and
// otherwise ErrUnauthenticated or ErrForbidden, reporting the refusal to
// the authorizer when it records them.
func Check(ctx context.Context, a Action, resource SRN) error {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	az, ok := AuthorizerFrom(ctx)
	if !ok {
		return fmt.Errorf("%w: %s can't be decided here", ErrForbidden, a)
	}
	d, err := az.Authorize(ctx, a, resource)
	if err != nil {
		return fmt.Errorf("%w: %s could not be decided", ErrForbidden, a)
	}
	if d.Allowed() {
		return nil
	}
	if p.Kind == KindAnonymous {
		return ErrUnauthenticated
	}
	if r, ok := az.(Refusals); ok {
		r.Refused(ctx, a, resource, d)
	}
	return fmt.Errorf("%w: %s on %s (%s)", ErrForbidden, a, resource, d.Outcome)
}

// Changed fills one field of an update event: when was and now differ,
// after points at now, for the event's data, and before at was, for its
// previous, so the event holds the fields that changed and nothing else.
// It reports whether they differ.
func Changed[T comparable](was, now T, after, before **T) bool {
	if was == now {
		return false
	}
	*after, *before = &now, &was
	return true
}

// ChangedList is Changed for a list, compared in order.
func ChangedList[T comparable](was, now []T, after, before **[]T) bool {
	if slices.Equal(was, now) {
		return false
	}
	w, n := slices.Clone(was), slices.Clone(now)
	if w == nil {
		w = []T{}
	}
	if n == nil {
		n = []T{}
	}
	*after, *before = &n, &w
	return true
}
