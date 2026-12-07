package sdk

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

func TestUnitWorkplace(t *testing.T) {
	var got []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		switch {
		case strings.Contains(r.URL.Path, "/fail"):
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"type":"urn:spaceweave:problem:state-conflict","title":"Conflict","status":409}`)
		case r.Method == http.MethodDelete && !strings.Contains(r.URL.Path, "/plans/"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/places"):
			jsonReply(w, map[string]any{"organisation": map[string]any{"id": "default", "name": "Acme", "version": 1}, "sites": []any{}})
		default:
			jsonReply(w, map[string]any{"id": "x", "name": "N", "version": 2, "timezone": "UTC", "ordinal": 1, "plans": []any{}})
		}
	})
	c := clientFor(t, handler, WithToken("op"))
	ctx := t.Context()
	steps := []struct {
		call func() error
		want string
	}{
		{func() error { _, err := c.GetPlaces(ctx); return err }, "GET /api/v1/places"},
		{func() error { _, err := c.OperatorPlaces(ctx); return err }, "GET /operator/v1/places"},
		{func() error {
			_, err := c.UpdateOrganisation(ctx, 1, operator.OrganisationInput{Name: "Acme"})
			return err
		}, `PUT /operator/v1/organisation?basedOn=1 {"name":"Acme"}`},
		{func() error {
			_, err := c.CreateSite(ctx, operator.SiteInput{Name: "HQ", Timezone: "UTC"})
			return err
		}, `POST /operator/v1/sites {"name":"HQ","timezone":"UTC"}`},
		{func() error {
			_, err := c.UpdateSite(ctx, "hq", 1, operator.SiteInput{Name: "HQ", Timezone: "UTC"})
			return err
		}, `PUT /operator/v1/sites/hq?basedOn=1 {"name":"HQ","timezone":"UTC"}`},
		{func() error { return c.DeleteSite(ctx, "hq", 2) }, "DELETE /operator/v1/sites/hq?basedOn=2"},
		{func() error {
			_, err := c.CreateBuilding(ctx, "hq", operator.BuildingInput{Name: "A"})
			return err
		}, `POST /operator/v1/sites/hq/buildings {"name":"A"}`},
		{func() error {
			_, err := c.UpdateBuilding(ctx, "a", 1, operator.BuildingInput{Name: "B"})
			return err
		}, `PUT /operator/v1/buildings/a?basedOn=1 {"name":"B"}`},
		{func() error { return c.DeleteBuilding(ctx, "a", 2) }, "DELETE /operator/v1/buildings/a?basedOn=2"},
		{func() error {
			_, err := c.CreateFloor(ctx, "a", operator.FloorInput{Name: "L1", Ordinal: 1})
			return err
		}, `POST /operator/v1/buildings/a/floors {"name":"L1","ordinal":1}`},
		{func() error {
			_, err := c.UpdateFloor(ctx, "l1", 1, operator.FloorInput{Name: "L2", Ordinal: 2})
			return err
		}, `PUT /operator/v1/floors/l1?basedOn=1 {"name":"L2","ordinal":2}`},
		{func() error { return c.DeleteFloor(ctx, "l1", 2) }, "DELETE /operator/v1/floors/l1?basedOn=2"},
		{
			func() error { _, err := c.AssignFloorPlan(ctx, "l1", 1, "p", true); return err },
			"PUT /operator/v1/floors/l1/plans/p?basedOn=1&current=true",
		},
		{
			func() error { _, err := c.UnassignFloorPlan(ctx, "l1", 2, "p"); return err },
			"DELETE /operator/v1/floors/l1/plans/p?basedOn=2",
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
	if err := c.DeleteSite(ctx, "fail", 1); !errors.As(err, &problem) || problem.Status != http.StatusConflict {
		t.Fatalf("%v", err)
	}
}
