package app

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/gateway/operations"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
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

// SyncPlaceParents tells the authorizer where every place and plan sits.
// Places live in a file, not the identity database, so they can't change
// in one transaction with their parent relationships: the gateway writes
// them after each change, and start-up writes them again in case a change
// was made to the file by hand or a write was lost.
func SyncPlaceParents(ctx context.Context, places wpapi.Service, auth idapi.Authorizer) error {
	p, err := places.Places(ctx)
	if err != nil {
		return fmt.Errorf("workplace: %w", err)
	}
	if err := auth.SyncParents(ctx, operations.ParentTuples(p)); err != nil {
		return fmt.Errorf("parent relationships: %w", err)
	}
	return nil
}
