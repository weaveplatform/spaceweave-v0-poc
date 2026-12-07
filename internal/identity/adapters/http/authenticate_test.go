package http_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var (
	l3     = api.Place{Kind: kernel.PlaceFloor, ID: "l3"}
	ground = api.Place{Kind: kernel.PlaceFloor, ID: "g"}
)

// authority holds plans.edit on L3 only, with plan p1 on L3.
type authority struct {
	authErr, planErr error
}

func (authority) Session(context.Context, string) (api.Principal, error) {
	return api.Principal{}, api.ErrUnauthenticated
}

func (authority) Token(context.Context, string) (api.Principal, error) {
	return api.Principal{ID: "tok", Kind: api.KindApplication, Via: api.ViaToken, Capabilities: []api.Capability{kernel.PlansEdit}}, nil
}

func (authority) Anonymous(context.Context) (api.Principal, error) {
	return api.Principal{Kind: api.KindAnonymous}, nil
}

func (a authority) Authorize(_ context.Context, c api.Capability, at api.Place) (api.Decision, error) {
	if a.authErr != nil {
		return api.Decision{}, a.authErr
	}
	return api.Decision{Allowed: c == kernel.PlansEdit && at == l3}, nil
}

func (authority) Scopes(context.Context, api.Capability) (api.Scope, error) { return api.Scope{}, nil }

func (a authority) PlanPlace(_ context.Context, id string) (api.Place, error) {
	if id == "p1" {
		return l3, a.planErr
	}
	return kernel.Organisation, a.planErr
}

func status(t *testing.T, auth api.Authenticator, rule idhttp.Rule) (int, bool) {
	t.Helper()
	var reached, scoped bool
	h := idhttp.Authenticate(auth, func(*http.Request, string) idhttp.Rule { return rule }, slog.New(slog.DiscardHandler))(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached = true
			_, scoped = kernel.AuthorizerFrom(r.Context())
		}))
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.Header.Set("Authorization", "Bearer swp_x")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if reached != (w.Code == http.StatusOK) {
		t.Fatalf("reached %v with %d", reached, w.Code)
	}
	return w.Code, scoped
}

func TestUnitRuleTargets(t *testing.T) {
	edit := func(place *api.Place, plan string) idhttp.Rule {
		return idhttp.Rule{Need: idhttp.Holds, Capability: kernel.PlansEdit, Place: place, Plan: plan}
	}
	org := kernel.Organisation
	for name, c := range map[string]struct {
		rule idhttp.Rule
		want int
	}{
		"held somewhere, no target": {edit(nil, ""), http.StatusOK},
		"at the place held":         {edit(&l3, ""), http.StatusOK},
		"at another place":          {edit(&ground, ""), http.StatusForbidden},
		"across the organisation":   {edit(&org, ""), http.StatusForbidden},
		"a plan on the floor held":  {edit(nil, "p1"), http.StatusOK},
		"a plan on no floor":        {edit(nil, "loose"), http.StatusForbidden},
		"not held anywhere":         {idhttp.Rule{Need: idhttp.Holds, Capability: kernel.PlansReview, Place: &l3}, http.StatusForbidden},
		"signed in, target ignored": {idhttp.Rule{Need: idhttp.SignedIn, Place: &ground}, http.StatusOK},
	} {
		if got, scoped := status(t, authority{}, c.rule); got != c.want || got == http.StatusOK && !scoped {
			t.Errorf("%s: %d (want %d), authorizer in context %v", name, got, c.want, scoped)
		}
	}
	// A policy that can't be evaluated refuses; one the places can't be
	// read for is unavailable, to be retried.
	if got, _ := status(t, authority{authErr: authz.ErrEvaluation}, edit(&l3, "")); got != http.StatusForbidden {
		t.Errorf("evaluation error: %d", got)
	}
	if got, _ := status(t, authority{authErr: errors.New("db")}, edit(&l3, "")); got != http.StatusServiceUnavailable {
		t.Errorf("authorizer error: %d", got)
	}
	if got, _ := status(t, authority{planErr: errors.New("places")}, edit(nil, "p1")); got != http.StatusServiceUnavailable {
		t.Errorf("plan place error: %d", got)
	}
}
