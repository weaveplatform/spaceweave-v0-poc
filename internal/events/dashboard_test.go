package events_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitDashboardAuditProjection(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	typeAt := siteMade.Type
	raw := []kernel.Event{
		{ID: "f", Type: typeAt, Time: at.Add(7 * time.Second)},
		{ID: "b", Type: "spaceweave.secret.site.secret_marker.v1", Time: at.Add(6 * time.Second)},
		{ID: "a", Type: typeAt, Time: at.Add(6 * time.Second)},
		{ID: "d", Type: typeAt, Time: at.Add(2 * time.Second)},
		{ID: "e", Type: typeAt, Time: at.Add(3 * time.Second)},
		{ID: "c", Type: typeAt, Time: at},
	}
	for i := range raw {
		raw[i].Actor = "user/secret_marker"
		raw[i].SourceIP = "198.51.100.12"
		raw[i].Subject = "srn:spaceweave:places::site/secret_marker"
		raw[i].Data = json.RawMessage(`{"site":"secret_marker","token":"secret_marker"}`)
	}
	if err := k.out.Append(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	preview, err := k.m.DashboardActivity(k.admin, api.DashboardQuery{Limit: 5})
	if err != nil || preview.Count != 6 || !preview.More || len(preview.Activity) != 5 {
		t.Fatalf("latest five: %+v, %v", preview, err)
	}
	if fallback := preview.Activity[1]; fallback.Area != "other" || fallback.Summary != "Audit event recorded" {
		t.Fatalf("unsafe fallback: %+v", fallback)
	}
	if preview.Activity[0].Summary != "A site was created" {
		t.Fatalf("unexpected description: %+v", preview.Activity[0])
	}
	body, err := json.Marshal(preview)
	if err != nil || strings.Contains(string(body), "secret_marker") || strings.Contains(string(body), "198.51.100.12") {
		t.Fatalf("projected data leaked: %s, %v", body, err)
	}

	var ids []string
	q := api.DashboardQuery{Limit: 2}
	for {
		page, err := k.m.DashboardActivity(k.admin, q)
		if err != nil || page.Count != len(raw) || len(page.Activity) == 0 {
			t.Fatalf("audit page: %+v, %v", page, err)
		}
		for _, event := range page.Activity {
			ids = append(ids, event.ID)
		}
		if !page.More {
			break
		}
		last := page.Activity[len(page.Activity)-1]
		q.BeforeID, q.BeforeAt = last.ID, last.At
	}
	if !slices.Equal(ids, []string{"f", "b", "a", "e", "d", "c"}) {
		t.Fatalf("dashboard order: %v", ids)
	}
	legacy, err := k.m.Events(k.admin, api.Query{})
	if err != nil || legacy.Events[0].Event.ID != "c" {
		t.Fatalf("event log's sequence order changed: %+v, %v", legacy, err)
	}
	if _, err := k.m.DashboardActivity(k.others, api.DashboardQuery{Limit: 5}); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("missing audit permission: %v", err)
	}
}
