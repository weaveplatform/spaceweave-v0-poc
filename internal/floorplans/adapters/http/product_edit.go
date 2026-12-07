package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

// maxEditBody bounds a layout edit's JSON. MaxEditItems items of a few
// hundred bytes each stay well under it.
const maxEditBody = 4 << 20

// maxEditProblems is how many plan-check problems a refused edit reports;
// the first few say what to fix, and a layout broken everywhere would
// otherwise make a reply as large as the edit.
const maxEditProblems = 20

func (p productServer) SaveFloorplanEdit(
	ctx context.Context,
	request transport.SaveFloorplanEditRequestObject,
) (transport.SaveFloorplanEditResponseObject, error) {
	if p.server.Edits == nil {
		return productProblem(http.StatusNotFound, "Resource not found."), nil
	}
	if _, err := p.server.plan(ctx, idapi.PlansEdit, request.Id); err != nil {
		return p.refusal(err), nil
	}
	e, err := p.server.Edits.SaveEdit(ctx, request.Id, request.Body.BasedOn, editItems(request.Body.Furniture))
	if err != nil {
		return p.editFailure(err), nil
	}
	return productJSON(http.StatusOK, productEntry(e)), nil
}

func (p productServer) PublishFloorplanEdit(
	ctx context.Context,
	request transport.PublishFloorplanEditRequestObject,
) (transport.PublishFloorplanEditResponseObject, error) {
	if p.server.Edits == nil {
		return productProblem(http.StatusNotFound, "Resource not found."), nil
	}
	// Publishing a layout approves the plan, so it is review, not editing.
	if _, err := p.server.plan(ctx, idapi.PlansReview, request.Id); err != nil {
		return p.refusal(err), nil
	}
	was, e, err := p.server.Edits.PublishEdit(ctx, request.Id, request.Body.BasedOn, editItems(request.Body.Furniture))
	if err != nil {
		return p.editFailure(err), nil
	}
	return productJSON(http.StatusOK, reviewReply{Plan: productEntry(e), Was: was}), nil
}

func (p productServer) DiscardFloorplanEdit(
	ctx context.Context,
	request transport.DiscardFloorplanEditRequestObject,
) (transport.DiscardFloorplanEditResponseObject, error) {
	if p.server.Edits == nil {
		return productProblem(http.StatusNotFound, "Resource not found."), nil
	}
	if _, err := p.server.plan(ctx, idapi.PlansEdit, request.Id); err != nil {
		return p.refusal(err), nil
	}
	e, err := p.server.Edits.DiscardEdit(request.Id)
	if err != nil {
		return p.failure(err), nil
	}
	return productJSON(http.StatusOK, productEntry(e)), nil
}

// editFailure says what is wrong with a refused layout, which the reviewer
// can fix, and otherwise answers as any other request does.
func (p productServer) editFailure(err error) productResponse {
	var invalid *api.EditError
	switch {
	case errors.As(err, &invalid):
		problems := invalid.Problems
		more := ""
		if len(problems) > maxEditProblems {
			more = "; …"
			problems = problems[:maxEditProblems]
		}
		return productProblem(http.StatusUnprocessableEntity,
			"The edited layout is not a valid plan: "+strings.Join(problems, "; ")+more)
	case errors.Is(err, api.ErrStale):
		return productProblem(http.StatusConflict,
			"The floorplan has changed since this edit began. Reload it and edit again.")
	default:
		return p.failure(err)
	}
}

// editItems turns the contract's items into the model's, keeping only the
// fields each item sets, so a saved item is the same JSON the tracer writes.
func editItems(in []transport.FurnitureItem) []api.Item {
	out := make([]api.Item, 0, len(in))
	for _, it := range in {
		m := api.Item{"id": it.Id, "type": it.Type, "x": it.X, "y": it.Y}
		for k, v := range map[string]*float64{
			"w": it.W, "d": it.D, "h": it.H, "r": it.R, "rot": it.Rot, "facing": it.Facing,
			"size": it.Size, "z0": it.Z0, "z1": it.Z1, "rise": it.Rise,
		} {
			if v != nil {
				m[k] = *v
			}
		}
		if it.Steps != nil {
			m["steps"] = *it.Steps
		}
		if it.Label != nil {
			m["label"] = *it.Label
		}
		if it.Mat != nil {
			m["mat"] = *it.Mat
		}
		out = append(out, m)
	}
	return out
}
