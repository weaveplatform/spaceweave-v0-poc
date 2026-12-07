package sdk

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

func TestUnitEvents(t *testing.T) {
	var got []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		switch {
		case strings.Contains(r.URL.Path, "/fail"):
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"urn:spaceweave:problem:not-found","title":"Not found","status":404}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/event-subscriptions"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"secret":"whsec_x","subscription":{"id":"sub_1"}}`)
		case strings.HasSuffix(r.URL.Path, "/test"), strings.HasSuffix(r.URL.Path, "/redeliver"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"d","eventId":"e"}`)
		default:
			jsonReply(w, map[string]any{"id": "x", "events": []any{}, "eventTypes": []any{}, "subscriptions": []any{}, "deliveries": []any{}})
		}
	})
	c := clientFor(t, handler, WithToken("op"))
	ctx := t.Context()
	prefix := "spaceweave.identity."
	in := operator.EventSubscriptionInput{Url: "https://example.com/h", EventTypes: []string{"*"}}
	steps := []struct {
		call func() error
		want string
	}{
		{
			func() error { _, err := c.Events(ctx, &operator.ListEventsParams{Type: &prefix}); return err },
			"GET /operator/v1/events?type=spaceweave.identity.",
		},
		{func() error { _, err := c.EventTypes(ctx); return err }, "GET /operator/v1/event-types"},
		{func() error { _, err := c.EventSubscriptions(ctx); return err }, "GET /operator/v1/event-subscriptions"},
		{
			func() error { _, err := c.CreateEventSubscription(ctx, in); return err },
			`POST /operator/v1/event-subscriptions {"eventTypes":["*"],"url":"https://example.com/h"}`,
		},
		{func() error { _, err := c.EventSubscription(ctx, "sub_1"); return err }, "GET /operator/v1/event-subscriptions/sub_1"},
		{
			func() error { _, err := c.UpdateEventSubscription(ctx, "sub_1", 2, in); return err },
			`PUT /operator/v1/event-subscriptions/sub_1?basedOn=2 {"eventTypes":["*"],"url":"https://example.com/h"}`,
		},
		{func() error { return c.DeleteEventSubscription(ctx, "sub_1") }, "DELETE /operator/v1/event-subscriptions/sub_1"},
		{
			func() error { _, err := c.RotateEventSubscriptionSecret(ctx, "sub_1"); return err },
			"POST /operator/v1/event-subscriptions/sub_1/secret",
		},
		{
			func() error { _, err := c.TestEventSubscription(ctx, "sub_1"); return err },
			"POST /operator/v1/event-subscriptions/sub_1/test",
		},
		{
			func() error { _, err := c.EventDeliveries(ctx, "sub_1"); return err },
			"GET /operator/v1/event-subscriptions/sub_1/deliveries",
		},
		{
			func() error { _, err := c.RedeliverEvent(ctx, "sub_1", "dlv_1"); return err },
			"POST /operator/v1/event-subscriptions/sub_1/deliveries/dlv_1/redeliver",
		},
	}
	for _, s := range steps {
		got = nil
		if err := s.call(); err != nil {
			t.Fatalf("%s: %v", s.want, err)
		}
		if len(got) != 1 || got[0] != s.want {
			t.Errorf("sent %q, want %q", got, s.want)
		}
	}
	var problem *Problem
	if err := c.DeleteEventSubscription(ctx, "fail"); !errors.As(err, &problem) || problem.Status != http.StatusNotFound {
		t.Fatalf("%v", err)
	}
}
