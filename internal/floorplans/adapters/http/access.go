package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

// errHidden and errDenied are the two refusals of a plan: someone who may
// not even see it is told it doesn't exist, so ids can't be probed; someone
// who sees it but may not change it is told so.
var (
	errHidden = errors.New("plan hidden")
	errDenied = errors.New("plan denied")
)

// planObject is a plan as a relationship's object.
func planObject(id string) string { return idapi.TypePlan + ":" + id }

func attrsOf(e api.Entry) idapi.Attrs { return idapi.Attrs{"status": string(e.Status)} }

// checker is the principal's checker, or nil when nothing decides per plan
// and the route's gate is the only one.
func (s *Server) checker(ctx context.Context) (idapi.Checker, error) {
	if s.Access == nil {
		return nil, nil //nolint:nilnil // nil checker means "no per-plan check"
	}
	ch, err := s.Access.For(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // identity names it
	}
	return ch, nil
}

// plan reads plan id and checks c on it. The route let through anyone who
// may do c to some plan; this is the check on this one.
func (s *Server) plan(ctx context.Context, c idapi.Capability, id string) (api.Entry, error) {
	e, err := s.Store.Get(id)
	if err != nil {
		return api.Entry{}, err //nolint:wrapcheck // the store's error is answered as is
	}
	ch, err := s.checker(ctx)
	if err != nil || ch == nil {
		return e, err
	}
	if !ch.Check(idapi.PlansView, planObject(id), attrsOf(e)).Allowed {
		return api.Entry{}, errHidden
	}
	if c != idapi.PlansView && !ch.Check(c, planObject(id), attrsOf(e)).Allowed {
		return api.Entry{}, errDenied
	}
	return e, nil
}

// visible is the plans the principal may see.
func (s *Server) visible(ctx context.Context, entries []api.Entry) ([]api.Entry, error) {
	ch, err := s.checker(ctx)
	if err != nil || ch == nil {
		return entries, err
	}
	out := make([]api.Entry, 0, len(entries))
	for _, e := range entries {
		if ch.Check(idapi.PlansView, planObject(e.ID), attrsOf(e)).Allowed {
			out = append(out, e)
		}
	}
	return out, nil
}

// own records the uploader as the new plan's owner.
func (s *Server) own(ctx context.Context, id string) error {
	if s.Access == nil {
		return nil
	}
	return s.Access.Own(ctx, planObject(id)) //nolint:wrapcheck // identity names it
}

// reviewCapability is what an action on a plan needs: approving or sending
// back is review, tracing again is editing.
func reviewCapability(a api.Action) idapi.Capability {
	if a == api.Approve || a == api.Reject {
		return idapi.PlansReview
	}
	return idapi.PlansEdit
}

// refusal is the product answer to a refused or unreadable plan.
func (p productServer) refusal(err error) productResponse {
	switch {
	case errors.Is(err, errHidden):
		return productProblem(http.StatusNotFound, "Resource not found.")
	case errors.Is(err, errDenied):
		return productProblem(http.StatusForbidden, "You don't have permission to do that to this plan.")
	case errors.Is(err, idapi.ErrUnauthenticated):
		return p.identityFailure(err)
	}
	return p.failure(err)
}

// legacyRefused answers the review tool's routes for a refused plan, and
// reports whether it did.
func (s *Server) legacyRefused(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errHidden):
		writeError(w, http.StatusNotFound, "no such plan")
	case errors.Is(err, errDenied):
		writeError(w, http.StatusForbidden, "you don't have permission to do that to this plan")
	default:
		return s.storeError(w, err)
	}
	return true
}
