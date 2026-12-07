package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type refs struct{}

func (refs) Ref(_, id string) string { return id }
func (refs) SRN(s kernel.SRN) string { return string(s) }
func (refs) Actor(string) string     { return "Sam" }

func TestUnitSubscriptionEventSentences(t *testing.T) {
	t.Parallel()
	cat, err := kernel.NewEventCatalogue(api.EventTypes())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		def        kernel.EventType
		data, want string
	}{
		{api.EventSubscriptionCreated.EventType, `{"subscription":"Ops"}`, "Sam started sending events to Ops"},
		{api.EventSubscriptionUpdated.EventType, `{"subscription":"Ops","enabled":true}`, "Sam turned on sending events to Ops"},
		{api.EventSubscriptionUpdated.EventType, `{"subscription":"Ops","enabled":false}`, "Sam turned off sending events to Ops"},
		{api.EventSubscriptionUpdated.EventType, `{"subscription":"Ops"}`, "Sam changed the event subscription Ops"},
		{api.EventSubscriptionDeleted.EventType, `{"subscription":"sub_1","url":"https://x"}`, "Sam stopped sending events to https://x"},
		{api.EventSubscriptionDeleted.EventType, `{"subscription":"sub_1"}`, "Sam stopped sending events to sub_1"},
		{api.EventSecretRotated.EventType, `{"subscription":"Ops"}`, "Sam replaced the signing secret of Ops"},
		{api.EventSubscriptionTested.EventType, `{"subscription":"Ops"}`, "Sam sent a test event to Ops"},
		{
			api.EventSubscriptionDisabled.EventType, `{"subscription":"Ops","reason":"failing","failingSince":"2026-12-01T09:00:00Z"}`,
			"Spaceweave turned off Ops: every delivery had failed since Tue, 01 Dec 2026",
		},
	} {
		if got := cat.Render(refs{}, kernel.Event{Type: c.def.Type, Data: json.RawMessage(c.data)}); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want %q", c.def.Type, got, c.want)
		}
	}
	b, err := api.Body(kernel.Event{ID: "e", Type: "t", Data: json.RawMessage(`{}`)})
	if err != nil || !strings.Contains(string(b), `"specversion"`) || !strings.Contains(string(b), `"data":{}`) {
		t.Fatalf("%s %v", b, err)
	}
}
