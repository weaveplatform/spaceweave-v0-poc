package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/gateway/operations"
	"github.com/weaveplatform/spaceweave/internal/gateway/ratelimit"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

type dashboardRouteAuth struct{ people }

func (dashboardRouteAuth) Session(context.Context, string) (idapi.Principal, error) {
	return idapi.Principal{Kind: idapi.KindUser, Via: idapi.ViaSession, ID: "session-owner"}, nil
}

type dashboardRouteUseCase struct{ dashapi.Dashboard }

func (dashboardRouteUseCase) Snapshot(context.Context, dashapi.Scope) (dashapi.Snapshot, error) {
	return dashapi.Snapshot{}, nil
}

func (dashboardRouteUseCase) UpdateView(_ context.Context, basedOn int, layout dashapi.Layout) (dashapi.View, error) {
	return dashapi.View{Version: basedOn + 1, Layout: layout}, nil
}

func TestUnitAdminDashboardAuthenticatedRoutes(t *testing.T) {
	dir, generated := site(t)
	auth := dashboardRouteAuth{people: people{tokens: map[string]idapi.Principal{
		"person": {ID: "bearer-owner", Kind: idapi.KindUser, Via: idapi.ViaToken},
		"app":    {ID: "application", Kind: idapi.KindApplication, Via: idapi.ViaToken},
	}}}
	rate := ratelimit.New(ratelimit.Limits{Expensive: ratelimit.Rate{Requests: 1, Per: time.Minute}}, time.Now)
	operator := &operations.Server{Dashboard: dashboardRouteUseCase{}, RateLimit: rate.Middleware}
	handler := Router(dir, generated, nil, http.NotFoundHandler(), Surfaces{Operator: operator.Handler(), Identity: auth})

	for _, tc := range []struct {
		name, method, path, credential string
		session, mutationHeader        bool
		status                         int
	}{
		{"anonymous", "GET", "", "", false, false, 401},
		{"application", "GET", "", "app", false, false, 403},
		{"application with an invalid write", "PUT", "/view", "app", false, false, 403},
		{"session needs header", "PUT", "/view?basedOn=0", "valid", true, false, 403},
		{"session with header", "PUT", "/view?basedOn=0", "valid", true, true, 200},
		{"personal bearer", "GET", "", "person", false, false, 200},
		{"personal bearer rate limited", "GET", "", "person", false, false, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/operator/v1/dashboard"+tc.path, nil)
			req.Host = "localhost"
			if tc.method == "PUT" {
				req = httptest.NewRequest(tc.method, "/operator/v1/dashboard"+tc.path, strings.NewReader(`{"columns":1,"cards":[]}`))
				req.Host = "localhost"
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.session {
				req.AddCookie(&http.Cookie{Name: idapi.CookieName, Value: tc.credential})
			} else if tc.credential != "" {
				req.Header.Set("Authorization", "Bearer "+tc.credential)
			}
			if tc.mutationHeader {
				req.Header.Set("X-Spaceweave", "1")
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.status || res.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("wrong response: %d %v %s", res.Code, res.Header(), res.Body.String())
			}
			if tc.status == 429 && res.Header().Get("Retry-After") == "" {
				t.Fatalf("missing Retry-After: %v", res.Header())
			}
		})
	}
}
