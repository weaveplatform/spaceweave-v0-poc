package sdk

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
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

// GetBranding is the brand the page shows.
func (c *Client) GetBranding(ctx context.Context) (*api.Branding, error) {
	return decoded[api.Branding](c.API.GetBranding(ctx))
}

// GetBrandingTheme returns the brand's stylesheet; the caller must close Body.
func (c *Client) GetBrandingTheme(ctx context.Context) (*http.Response, error) {
	return checked(c.API.GetBrandingTheme(ctx))
}

// OperatorBranding is the brand as operators edit it. Its Version is the
// basedOn a change names.
func (c *Client) OperatorBranding(ctx context.Context) (*operator.Branding, error) {
	return decoded[operator.Branding](c.Operator.GetOperatorBranding(ctx))
}

// SaveBranding replaces the brand's identity and themes, keeping its logos.
// A brand changed since basedOn refuses it with 409.
func (c *Client) SaveBranding(ctx context.Context, basedOn string, brand operator.BrandInput) (*operator.Branding, error) {
	return decoded[operator.Branding](c.Operator.SaveBranding(ctx, operator.BrandingRequest{BasedOn: basedOn, Brand: brand}))
}

// PutLogo uploads an image (PNG, WebP, ICO or SVG, at most 512 KiB) into a
// logo slot.
func (c *Client) PutLogo(ctx context.Context, basedOn string, kind LogoKind, image io.Reader) (*operator.Branding, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: logo slot %q", ErrInput, kind)
	}
	// Buffered so a retry can send it again.
	data, err := io.ReadAll(io.LimitReader(image, maxLogo+1))
	if err != nil {
		return nil, fmt.Errorf("read logo: %w", err)
	}
	if len(data) > maxLogo {
		return nil, fmt.Errorf("%w: a logo may be at most %d KiB", ErrInput, maxLogo>>10)
	}
	return decoded[operator.Branding](c.Operator.PutBrandingLogoWithBody(
		ctx, kind, &operator.PutBrandingLogoParams{BasedOn: basedOn}, "application/octet-stream", bytes.NewReader(data),
	))
}

// RemoveLogo empties a logo slot.
func (c *Client) RemoveLogo(ctx context.Context, basedOn string, kind LogoKind) (*operator.Branding, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: logo slot %q", ErrInput, kind)
	}
	return decoded[operator.Branding](c.Operator.RemoveBrandingLogo(
		ctx, operator.RemoveBrandingLogoParamsKind(kind), &operator.RemoveBrandingLogoParams{BasedOn: basedOn},
	))
}

// ResetBranding drops the operators' edits, returning to the configured brand.
func (c *Client) ResetBranding(ctx context.Context) (*operator.Branding, error) {
	return decoded[operator.Branding](c.Operator.ResetBranding(ctx))
}

// GetBrandingAsset returns one of the current brand's logos by its SHA-256;
// the caller must close Body.
func (c *Client) GetBrandingAsset(ctx context.Context, sha string) (*http.Response, error) {
	return checked(c.API.GetBrandingAsset(ctx, sha))
}

// GetBrandingFavicon returns the brand's favicon, else its icon logo; the
// caller must close Body. A brand with neither is a 404 Problem.
func (c *Client) GetBrandingFavicon(ctx context.Context) (*http.Response, error) {
	return checked(c.API.GetBrandingFavicon(ctx))
}
