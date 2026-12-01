package app

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/store"
	"github.com/weaveplatform/spaceweave/internal/platform/blob"
)

// OpenBranding is the brand for c's output folder: the configured brand,
// its logo files stored in blobs (content-addressed, so a restart stores
// nothing new), and any edit operators have saved.
func OpenBranding(ctx context.Context, c config.Config, blobs blob.Store) (*store.Store, error) {
	brand := c.Branding.Brand()
	if brand != nil {
		brand.Logos = map[brandapi.LogoKind]brandapi.Logo{}
		files := c.Branding.Files()
		for _, kind := range brandapi.LogoKinds {
			path, ok := files[kind]
			if !ok {
				continue
			}
			l, err := store.ImportLogo(ctx, blobs, path)
			if err != nil {
				return nil, fmt.Errorf("branding: %w", err)
			}
			brand.Logos[kind] = l
		}
		if len(brand.Logos) == 0 {
			brand.Logos = nil
		}
	}
	s, err := store.New(c.Output, blobs, brand, c.Branding.Editable)
	if err != nil {
		return nil, fmt.Errorf("branding: %w", err)
	}
	return s, nil
}
