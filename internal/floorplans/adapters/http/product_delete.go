package server

import (
	"context"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

func (p productServer) DeleteFloorplan(
	ctx context.Context,
	request transport.DeleteFloorplanRequestObject,
) (transport.DeleteFloorplanResponseObject, error) {
	if _, err := p.server.plan(ctx, idapi.PlansEdit, request.Id); err != nil {
		return p.refusal(err), nil
	}
	if err := p.server.Store.Delete(request.Id); err != nil {
		return p.failure(err), nil
	}
	// The plan's owner and any grants on it go with it, so a later plan
	// that happened to get the same id starts with none.
	if p.server.Access != nil {
		if err := p.server.Access.Disown(ctx, planObject(request.Id)); err != nil {
			return p.failure(err), nil
		}
	}
	return transport.DeleteFloorplan204Response{}, nil
}
