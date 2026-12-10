package operations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
)

type dashboardTransport struct {
	dashapi.Dashboard
	basedOn int
}

func (*dashboardTransport) Snapshot(_ context.Context, scope dashapi.Scope) (dashapi.Snapshot, error) {
	return dashapi.Snapshot{
		Scope: scope,
		Sites: []dashapi.Site{{ID: "north", Name: "North"}},
		Cards: []dashapi.Card{
			{ID: dashapi.FloorPlanStatus, Buckets: []dashapi.Bucket{{ID: "review", Count: 2}}},
			{ID: dashapi.AuditActivity, OrganisationWide: true, Unavailable: true},
		},
	}, nil
}

func (d *dashboardTransport) UpdateView(_ context.Context, version int, layout dashapi.Layout) (dashapi.View, error) {
	d.basedOn = version
	return dashapi.View{Version: version + 1, Layout: layout}, nil
}

func (d *dashboardTransport) ResetView(_ context.Context, version int) (dashapi.View, error) {
	d.basedOn = version
	return dashapi.View{Version: version + 1, Layout: dashapi.Layout{Columns: 2}}, nil
}

func TestUnitAdminDashboardTransport(t *testing.T) {
	stub := &dashboardTransport{basedOn: -1}
	handler := (&Server{Dashboard: stub}).Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/operator/v1/dashboard"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	const valid = `{"columns":1,"cards":[{"cardId":"auditActivity","column":1,"visible":false}]}`
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"missing version", "PUT", "/view", valid, 400},
		{"missing reset version", "DELETE", "/view", "", 400},
		{"negative version", "PUT", "/view?basedOn=-1", valid, 400},
		{"unexpected field", "PUT", "/view?basedOn=0", `{"columns":1,"cards":[],"typo":true}`, 400},
		{"missing nested field", "PUT", "/view?basedOn=0", `{"columns":1,"cards":[{"cardId":"auditActivity","column":1}]}`, 400},
		{"oversized", "PUT", "/view?basedOn=0", strings.Repeat(" ", maxBody+1), 413},
		{"explicit zero", "PUT", "/view?basedOn=0", valid, 200},
		{"reset explicit zero", "DELETE", "/view?basedOn=0", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := do(tc.method, tc.path, tc.body)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.status == 200 {
				if stub.basedOn != 0 || w.Header().Get("Cache-Control") != dashboardCacheControl {
					t.Fatalf("wrong version or cache policy: %d %v", stub.basedOn, w.Header())
				}
			} else if stub.basedOn != -1 || w.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("unexpected mutation or problem content: %d %v", stub.basedOn, w.Header())
			}
		})
	}
	w := do(http.MethodGet, "?siteId=north", "")
	var snapshot operator.AdminDashboardSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || snapshot.Scope.Kind != "site" || len(snapshot.Cards) != 2 ||
		snapshot.Cards[0].Status != "ready" || snapshot.Cards[0].Buckets[0].Count != 2 ||
		snapshot.Cards[1].Status != "unavailable" || snapshot.Cards[1].Scope != "organisationWide" || snapshot.Cards[1].Buckets == nil {
		t.Fatalf("partial source failure lost data: %s", w.Body.String())
	}
}
