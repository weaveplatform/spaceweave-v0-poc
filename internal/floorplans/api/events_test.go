package api_test

import (
	"encoding/json"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type refs struct{}

func (refs) Ref(_, id string) string { return id }
func (refs) SRN(s kernel.SRN) string { return string(s) }
func (refs) Actor(string) string     { return "Sam" }

func TestUnitPlanEventSentences(t *testing.T) {
	t.Parallel()
	cat, err := kernel.NewEventCatalogue(api.EventTypes())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		def        kernel.EventType
		data, want string
	}{
		{api.EventFileAttached.EventType, `{"plan":"P","file":{"role":"spaces","name":"s.dxf"}}`, "Sam added the space plan s.dxf to P"},
		{api.EventFileDetached.EventType, `{"plan":"P"}`, "Sam removed a file from P"},
		{api.EventPlanRejected.EventType, `{"plan":"P"}`, "Sam sent P back"},
		{api.EventPlanDeleted.EventType, `{"plan":"P"}`, "Sam deleted the floor plan P"},
		{api.EventPlanEdited.EventType, `{"plan":"P"}`, "Sam saved layout changes to P"},
		{api.EventEditDiscarded.EventType, `{"plan":"P"}`, "Sam discarded unpublished layout changes to P"},
		{api.EventPlanPublished.EventType, `{"plan":"P"}`, "Sam published layout changes to P"},
	} {
		if got := cat.Render(refs{}, kernel.Event{Type: c.def.Type, Data: json.RawMessage(c.data)}); got != c.want {
			t.Errorf("%s: %q, want %q", c.def.Type, got, c.want)
		}
	}
	for to, want := range map[api.Status]string{
		api.Converting: api.EventConversionStarted.Type, api.Tracing: api.EventTracingStarted.Type,
		api.Draft: api.EventPlanSubmitted.Type, api.Failed: api.EventPlanFailed.Type,
		api.Approved: api.EventPlanApproved.Type, api.Queued: api.EventPlanRequeued.Type,
	} {
		if got := api.TransitionEvent(to).Type; got != want {
			t.Errorf("to %s: %s", to, got)
		}
	}
	for a, want := range map[api.Action]string{
		api.Approve: api.EventPlanApproved.Type, api.Reject: api.EventPlanRejected.Type,
		api.Retry: api.EventPlanRetried.Type, api.Retrace: api.EventRetraceRequested.Type,
	} {
		if got := api.ReviewEvent(a).Type; got != want {
			t.Errorf("%s: %s", a, got)
		}
	}
}
