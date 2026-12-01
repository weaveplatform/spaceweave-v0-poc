package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	transport "github.com/weaveplatform/spaceweave/internal/transport/gen/api"
)

// BrandAssets is where the brand's logos are served; api.Settings.View links
// them under it.
const BrandAssets = productPrefix + "/branding/assets/"

// Headers for the branding routes. The stylesheet and favicon change when
// the brand does, so they revalidate. A logo's link is its digest, so it
// never changes. Logos may be SVG, which runs script if opened as a
// document: the sandbox forbids that, whatever the file holds.
const (
	revalidate = "no-cache"
	immutable  = "public, max-age=31536000, immutable"
	sandboxed  = "sandbox; default-src 'none'; style-src 'unsafe-inline'"
)

// GetBranding is the brand the page shows.
func (p productServer) GetBranding(
	ctx context.Context,
	_ transport.GetBrandingRequestObject,
) (transport.GetBrandingResponseObject, error) {
	if p.server.Branding == nil {
		return productProblem(http.StatusNotFound, "Branding is not served here."), nil
	}
	st, err := p.server.Branding.Get(ctx)
	if err != nil {
		return p.brandFailure(err), nil
	}
	return productJSON(http.StatusOK, st.View(BrandAssets)), nil
}

// GetBrandingTheme is the brand's stylesheet.
func (p productServer) GetBrandingTheme(
	ctx context.Context,
	_ transport.GetBrandingThemeRequestObject,
) (transport.GetBrandingThemeResponseObject, error) {
	if p.server.Branding == nil {
		return productProblem(http.StatusNotFound, "Branding is not served here."), nil
	}
	css, err := p.server.Branding.CSS(ctx)
	if err != nil {
		return p.brandFailure(err), nil
	}
	return productResponse{
		status: http.StatusOK, contentType: "text/css; charset=utf-8",
		reader: io.NopCloser(bytes.NewReader(css)), headers: map[string]string{"Cache-Control": revalidate},
	}, nil
}

// GetBrandingFavicon is the brand's favicon, else its icon.
func (p productServer) GetBrandingFavicon(
	ctx context.Context,
	_ transport.GetBrandingFaviconRequestObject,
) (transport.GetBrandingFaviconResponseObject, error) {
	if p.server.Branding == nil {
		return productProblem(http.StatusNotFound, "Branding is not served here."), nil
	}
	r, l, err := p.server.Branding.Logo(ctx, brandapi.Favicon)
	if err != nil {
		return p.brandFailure(err), nil
	}
	return logoResponse(r, l, map[string]string{"Cache-Control": revalidate, "Content-Security-Policy": sandboxed}), nil
}

// GetBrandingAsset is one of the brand's logos by digest.
func (p productServer) GetBrandingAsset(
	ctx context.Context,
	req transport.GetBrandingAssetRequestObject,
) (transport.GetBrandingAssetResponseObject, error) {
	if p.server.Branding == nil {
		return productProblem(http.StatusNotFound, "Branding is not served here."), nil
	}
	r, l, err := p.server.Branding.Asset(ctx, req.Sha)
	if err != nil {
		return p.brandFailure(err), nil
	}
	return logoResponse(r, l, map[string]string{"Cache-Control": immutable, "Content-Security-Policy": sandboxed}), nil
}

func logoResponse(r io.ReadCloser, l brandapi.Logo, headers map[string]string) productResponse {
	return productResponse{status: http.StatusOK, contentType: l.Type, reader: r, headers: headers}
}

// brandFailure answers a branding read that failed. Only a missing logo is
// the caller's: anything else (an unreadable edit, a blob store that
// doesn't answer) is logged and reported as unavailable.
func (p productServer) brandFailure(err error) productResponse {
	if errors.Is(err, brandapi.ErrNotFound) {
		return productProblem(http.StatusNotFound, "The brand has no such logo.")
	}
	p.server.log().Error("branding unavailable", "err", err)
	return productProblem(http.StatusServiceUnavailable, "The brand is temporarily unavailable.")
}
