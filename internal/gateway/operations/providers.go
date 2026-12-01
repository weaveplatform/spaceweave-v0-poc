package operations

import (
	"context"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
)

// ListIdentityProviders lists the single sign-on providers.
func (s *Server) ListIdentityProviders(
	ctx context.Context,
	_ operator.ListIdentityProvidersRequestObject,
) (operator.ListIdentityProvidersResponseObject, error) {
	out, err := admin[operator.ProviderList](ctx, s, false, func(struct{}) (any, error) {
		ps, err := s.Identity.Providers(ctx)
		return map[string]any{"providers": ps}, err //nolint:wrapcheck // admin answers it
	})
	return operator.ListIdentityProviders200JSONResponse(out), err
}

// CreateIdentityProvider adds a provider.
func (s *Server) CreateIdentityProvider(
	ctx context.Context,
	_ operator.CreateIdentityProviderRequestObject,
) (operator.CreateIdentityProviderResponseObject, error) {
	out, err := admin[operator.Provider](ctx, s, true, func(in idapi.ProviderInput) (any, error) {
		return s.Identity.CreateProvider(ctx, in)
	})
	return operator.CreateIdentityProvider201JSONResponse(out), err
}

// GetIdentityProvider is one provider.
func (s *Server) GetIdentityProvider(
	ctx context.Context,
	req operator.GetIdentityProviderRequestObject,
) (operator.GetIdentityProviderResponseObject, error) {
	out, err := admin[operator.Provider](ctx, s, false, func(struct{}) (any, error) {
		return s.Identity.Provider(ctx, req.ProviderId)
	})
	return operator.GetIdentityProvider200JSONResponse(out), err
}

// UpdateIdentityProvider changes a provider.
func (s *Server) UpdateIdentityProvider(
	ctx context.Context,
	req operator.UpdateIdentityProviderRequestObject,
) (operator.UpdateIdentityProviderResponseObject, error) {
	out, err := admin[operator.Provider](ctx, s, true, func(in idapi.ProviderInput) (any, error) {
		return s.Identity.UpdateProvider(ctx, req.ProviderId, req.Params.BasedOn, in)
	})
	return operator.UpdateIdentityProvider200JSONResponse(out), err
}

// DeleteIdentityProvider removes a provider.
func (s *Server) DeleteIdentityProvider(
	ctx context.Context,
	req operator.DeleteIdentityProviderRequestObject,
) (operator.DeleteIdentityProviderResponseObject, error) {
	_, err := admin[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Identity.DeleteProvider(ctx, req.ProviderId, req.Params.BasedOn)
	})
	return operator.DeleteIdentityProvider204Response{}, err
}

// CheckIdentityProvider reads a provider's discovery document.
func (s *Server) CheckIdentityProvider(
	ctx context.Context,
	req operator.CheckIdentityProviderRequestObject,
) (operator.CheckIdentityProviderResponseObject, error) {
	out, err := admin[operator.ProviderCheck](ctx, s, false, func(struct{}) (any, error) {
		return s.Identity.CheckProvider(ctx, req.ProviderId)
	})
	return operator.CheckIdentityProvider200JSONResponse(out), err
}
