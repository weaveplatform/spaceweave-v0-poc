package kernel_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// plainNames names everything by its id.
type plainNames struct{}

func (plainNames) Ref(kind, id string) string { return kind + ":" + id }
func (plainNames) SRN(s kernel.SRN) string    { return string(s) }
func (plainNames) Actor(ref string) string    { return "<" + ref + ">" }

type thing struct {
	Thing string `json:"thing"`
}

var (
	made = kernel.DefineEvent("test", "thing", "made", 1, "A thing was made",
		func(n kernel.Names, e kernel.Event, d thing) string {
			return n.Actor(e.Actor) + " made " + n.Ref("thing", d.Thing)
		})
	refused = kernel.DefineEvent("test", "thing", "refused", 2, "A thing was refused",
		func(kernel.Names, kernel.Event, thing) string { return "no" }).Refusal()
)

func TestUnitEventDefinitions(t *testing.T) {
	t.Parallel()
	if made.Type != "spaceweave.test.thing.made.v1" || made.Source() != "/test" || made.Outcome != "" ||
		refused.Outcome != kernel.OutcomeRefused || refused.Version != 2 {
		t.Fatalf("%+v %+v", made, refused)
	}
	d := made.Draft("srn:x", thing{Thing: "t1"})
	if d.Type != made.Type || d.Source != "/test" || d.Subject != "srn:x" || d.Data.(thing).Thing != "t1" {
		t.Fatalf("draft %+v", d)
	}
	e := kernel.Event{Type: made.Type, Actor: "user/u1", Data: json.RawMessage(`{"thing":"t1"}`)}
	if got := made.Render(plainNames{}, e); got != "<user/u1> made thing:t1" {
		t.Fatalf("render %q", got)
	}
	e.Data = json.RawMessage(`[`)
	if got := made.Render(plainNames{}, e); got != "<user/u1>: A thing was made" {
		t.Fatalf("bad data %q", got)
	}
	if got := (kernel.EventType{}).Render(plainNames{}, kernel.Event{Type: "x"}); got != "x" {
		t.Fatalf("no renderer %q", got)
	}
	for _, bad := range []func(){
		func() { kernel.DefineEvent[thing]("Bad", "x", "y", 1, "", nil) },
		func() { kernel.DefineEvent[thing]("a", "x", "y", 0, "", nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("a bad definition didn't panic")
				}
			}()
			bad()
		}()
	}
}

func TestUnitEventCatalogue(t *testing.T) {
	t.Parallel()
	c, err := kernel.NewEventCatalogue([]kernel.EventType{made.EventType}, []kernel.EventType{refused.EventType})
	if err != nil {
		t.Fatal(err)
	}
	if ts := c.Types(); len(ts) != 2 || ts[1].Type != refused.Type {
		t.Fatalf("types %+v", ts)
	}
	if got, ok := c.Lookup(refused.Type); !ok || got.Outcome != kernel.OutcomeRefused {
		t.Fatalf("lookup %+v", got)
	}
	if _, ok := c.Lookup("nope"); ok {
		t.Fatal("found nope")
	}
	e := kernel.Event{Type: made.Type, Actor: "system", Data: json.RawMessage(`{"thing":"t"}`)}
	if got := c.Render(plainNames{}, e); got != "<system> made thing:t" {
		t.Fatalf("render %q", got)
	}
	if got := c.Render(plainNames{}, kernel.Event{Type: "spaceweave.x.y.z.v1", Actor: "system"}); got != "<system>: spaceweave.x.y.z.v1" {
		t.Fatalf("unknown %q", got)
	}
	if _, err := kernel.NewEventCatalogue([]kernel.EventType{made.EventType, made.EventType}); !errors.Is(err, kernel.ErrEventCatalogue) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := kernel.NewEventCatalogue([]kernel.EventType{{Type: "x.y"}}); !errors.Is(err, kernel.ErrEventCatalogue) {
		t.Fatalf("bad name: %v", err)
	}
	if kernel.AreaOf("spaceweave.places.site.created.v1") != "places" || kernel.AreaOf("x") != "" {
		t.Fatal("area")
	}
}

func TestUnitEventContext(t *testing.T) {
	t.Parallel()
	if err := kernel.Discard.Publish(t.Context(), made.Draft("", thing{})); err != nil {
		t.Fatal(err)
	}
	if r := kernel.RequestFrom(t.Context()); r != (kernel.Request{}) {
		t.Fatalf("empty %+v", r)
	}
	ctx := kernel.WithRequest(t.Context(), kernel.Request{ID: "req_1", SourceIP: "127.0.0.1"})
	if r := kernel.RequestFrom(ctx); r.ID != "req_1" || r.SourceIP != "127.0.0.1" {
		t.Fatalf("request %+v", r)
	}
	for _, c := range []struct {
		p           kernel.Principal
		ref, method string
	}{
		{kernel.Principal{ID: "u", Kind: kernel.KindUser, Via: kernel.ViaSession}, "user/u", "session"},
		{kernel.Principal{ID: "u", Kind: kernel.KindUser, Via: kernel.ViaToken}, "user/u", "personal-token"},
		{kernel.Principal{ID: "a", Kind: kernel.KindApplication, Via: kernel.ViaToken}, "token/a", "application-token"},
		{kernel.Principal{Kind: kernel.KindAnonymous, Via: kernel.ViaAnonymous}, "anonymous", "anonymous"},
	} {
		if c.p.Ref() != c.ref || c.p.AuthMethod() != c.method {
			t.Errorf("%+v: %s %s", c.p, c.p.Ref(), c.p.AuthMethod())
		}
	}
}

func TestUnitChanged(t *testing.T) {
	t.Parallel()
	var after, before *string
	if kernel.Changed("a", "a", &after, &before) || after != nil {
		t.Fatal("unchanged")
	}
	if !kernel.Changed("a", "b", &after, &before) || *after != "b" || *before != "a" {
		t.Fatal("changed")
	}
	var la, lb *[]string
	if kernel.ChangedList([]string{"x"}, []string{"x"}, &la, &lb) || la != nil {
		t.Fatal("list unchanged")
	}
	if !kernel.ChangedList(nil, []string{"x"}, &la, &lb) || len(*la) != 1 || *lb == nil || len(*lb) != 0 {
		t.Fatal("list changed")
	}
	if !kernel.ChangedList([]string{"x"}, nil, &la, &lb) || *la == nil || len(*la) != 0 {
		t.Fatal("list emptied")
	}
}

// deciding answers every question with d, or err, and notes refusals.
type deciding struct {
	d       kernel.Decision
	err     error
	refused []kernel.Action
}

func (a *deciding) Authorize(context.Context, kernel.Action, kernel.SRN) (kernel.Decision, error) {
	return a.d, a.err
}

func (*deciding) Places(context.Context) (kernel.PlaceTree, error) { return kernel.PlaceTree{}, nil }

func (a *deciding) Refused(_ context.Context, act kernel.Action, _ kernel.SRN, _ kernel.Decision) {
	a.refused = append(a.refused, act)
}

func TestUnitCheck(t *testing.T) {
	t.Parallel()
	user := kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "u", Kind: kernel.KindUser, Via: kernel.ViaSession})
	anon := kernel.WithPrincipal(t.Context(), kernel.Principal{Kind: kernel.KindAnonymous, Via: kernel.ViaAnonymous})
	if err := kernel.Check(t.Context(), kernel.ListEvents, kernel.EventLogSRN); !errors.Is(err, kernel.ErrUnauthenticated) {
		t.Fatalf("no principal: %v", err)
	}
	if err := kernel.Check(user, kernel.ListEvents, kernel.EventLogSRN); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("no authorizer: %v", err)
	}
	broken := &deciding{err: errors.New("down")}
	if err := kernel.Check(kernel.WithAuthorizer(user, broken), kernel.ListEvents, kernel.EventLogSRN); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("undecided: %v", err)
	}
	yes := &deciding{d: kernel.Decision{Outcome: kernel.Allowed}}
	if err := kernel.Check(kernel.WithAuthorizer(user, yes), kernel.ListEvents, kernel.EventLogSRN); err != nil {
		t.Fatal(err)
	}
	no := &deciding{d: kernel.Decision{Outcome: kernel.ImplicitDeny}}
	if err := kernel.Check(kernel.WithAuthorizer(anon, no), kernel.ListEvents, kernel.EventLogSRN); !errors.Is(err, kernel.ErrUnauthenticated) {
		t.Fatalf("anonymous: %v", err)
	}
	if len(no.refused) != 0 {
		t.Fatal("an anonymous refusal was recorded")
	}
	if err := kernel.Check(kernel.WithAuthorizer(user, no), kernel.ListEvents, kernel.EventLogSRN); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("refused: %v", err)
	}
	if len(no.refused) != 1 || no.refused[0] != kernel.ListEvents {
		t.Fatalf("refusals %v", no.refused)
	}
}
