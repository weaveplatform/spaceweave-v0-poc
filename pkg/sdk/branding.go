package sdk

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// LogoKind names a logo slot: full, icon or favicon.
type LogoKind = operator.PutBrandingLogoParamsKind

// The logo slots.
const (
	LogoFull    LogoKind = operator.PutBrandingLogoParamsKindFull
	LogoIcon    LogoKind = operator.PutBrandingLogoParamsKindIcon
	LogoFavicon LogoKind = operator.PutBrandingLogoParamsKindFavicon
)

// maxLogo matches the server's limit (internal/branding/core.MaxLogo), so
// an oversized file fails here without being sent.
const maxLogo = 512 << 10

// PutLogo uploads an image (PNG, WebP, ICO or SVG, at most 512 KiB) into a
// logo slot of the brand at version basedOn.
func (c *Client) PutLogo(ctx context.Context, basedOn string, kind LogoKind, image io.Reader) (*operator.Branding, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: logo slot %q", ErrInput, kind)
	}
	// Buffered so its size is known before it is sent.
	data, err := io.ReadAll(io.LimitReader(image, maxLogo+1))
	if err != nil {
		return nil, fmt.Errorf("read logo: %w", err)
	}
	if len(data) > maxLogo {
		return nil, fmt.Errorf("%w: a logo may be at most %d KiB", ErrInput, maxLogo>>10)
	}
	r, err := c.Operator.PutBrandingLogoWithBodyWithResponse(
		ctx, kind, &operator.PutBrandingLogoParams{BasedOn: basedOn}, "application/octet-stream", bytes.NewReader(data),
	)
	if err != nil {
		return nil, fmt.Errorf("put logo: %w", err)
	}
	if err := Check(r.HTTPResponse, r.Body); err != nil {
		return nil, err
	}
	if r.JSON200 == nil {
		return nil, fmt.Errorf("put logo: %w", ErrNoResponse)
	}
	return r.JSON200, nil
}
