package app

import (
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/app/config"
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
