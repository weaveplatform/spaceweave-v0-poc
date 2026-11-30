package server

import (
	"context"

	transport "github.com/weaveplatform/spaceweave/internal/transport/gen/api"
)

func (p productServer) DeleteFloorplan(
	_ context.Context,
	request transport.DeleteFloorplanRequestObject,
) (transport.DeleteFloorplanResponseObject, error) {
	if err := p.server.Store.Delete(request.Id); err != nil {
		return p.failure(err), nil
	}
	return transport.DeleteFloorplan204Response{}, nil
}
