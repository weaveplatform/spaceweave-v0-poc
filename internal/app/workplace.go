package app

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
	"github.com/weaveplatform/spaceweave/internal/workplace/store"
)

// OpenWorkplace is the organisation and its places for c's output folder.
func OpenWorkplace(c config.Config) (*store.Store, error) {
	s, err := store.New(c.Output, c.OrganisationInput())
	if err != nil {
		return nil, fmt.Errorf("workplace: %w", err)
	}
	return s, nil
}

// PlaceTree is the place tree role assignments are scoped to, read from the
// workplace on each request so a site added a moment ago can be granted.
func PlaceTree(places wpapi.Service) func(ctx context.Context) (kernel.PlaceTree, error) {
	return func(ctx context.Context) (kernel.PlaceTree, error) {
		p, err := places.Places(ctx)
		if err != nil {
			return kernel.PlaceTree{}, fmt.Errorf("places: %w", err)
		}
		return p.Kernel(), nil
	}
}
