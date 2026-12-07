package server

import (
	"context"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	transport "github.com/weaveplatform/spaceweave/internal/platform/gen/api"
)

func (p productServer) DeleteFloorplan(
	ctx context.Context,
	request transport.DeleteFloorplanRequestObject,
) (transport.DeleteFloorplanResponseObject, error) {
	if err := api.As(ctx, p.server.Store).Delete(request.Id); err != nil {
		return p.failure(err), nil
	}
	return transport.DeleteFloorplan204Response{}, nil
}
