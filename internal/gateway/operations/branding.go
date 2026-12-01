package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	brandapi "github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
	operator "github.com/weaveplatform/spaceweave/internal/transport/gen/operator"
)

// Brand is the brand operators read and change.
type Brand interface {
	brandapi.Service
	brandapi.Editor
}

// BrandAssets is the product route the page loads logos from; it must match
// the floorplans product adapter's BrandAssets.
const BrandAssets = "/api/v1/branding/assets/"

// maxProblems keeps a 422 readable.
const maxProblems = 20

// brandRequest is the save body. It is decoded strictly (decodeStrict): the
// generated body type drops fields it doesn't know, which would turn a
// mistyped token into one silently ignored.
type brandRequest struct {
	BasedOn string         `json:"basedOn"`
	Brand   brandapi.Brand `json:"brand"`
}

// GetOperatorBranding is the brand as operators edit it.
func (s *Server) GetOperatorBranding(
	ctx context.Context,
	_ operator.GetOperatorBrandingRequestObject,
) (operator.GetOperatorBrandingResponseObject, error) {
	view, err := s.brand(ctx, func(b Brand) (brandapi.Settings, error) { return b.Get(ctx) })
	if err != nil {
		return nil, err
	}
	return operator.GetOperatorBranding200JSONResponse(view), nil
}

// SaveBranding replaces the brand's identity and themes.
func (s *Server) SaveBranding(
	ctx context.Context,
	_ operator.SaveBrandingRequestObject,
) (operator.SaveBrandingResponseObject, error) {
	var req brandRequest
	if err := decodeStrict(ctx, &req); err != nil {
		return nil, err
	}
	view, err := s.brand(ctx, func(b Brand) (brandapi.Settings, error) { return b.Save(ctx, req.BasedOn, req.Brand) })
	if err != nil {
		return nil, err
	}
	return operator.SaveBranding200JSONResponse(view), nil
}

// ResetBranding drops the operators' edits.
func (s *Server) ResetBranding(
	ctx context.Context,
	_ operator.ResetBrandingRequestObject,
) (operator.ResetBrandingResponseObject, error) {
	view, err := s.brand(ctx, func(b Brand) (brandapi.Settings, error) { return b.Reset(ctx) })
	if err != nil {
		return nil, err
	}
	return operator.ResetBranding200JSONResponse(view), nil
}

// PutBrandingLogo uploads a logo into its slot.
func (s *Server) PutBrandingLogo(
	ctx context.Context,
	req operator.PutBrandingLogoRequestObject,
) (operator.PutBrandingLogoResponseObject, error) {
	if err := logoSlot(string(req.Kind)); err != nil {
		return nil, err
	}
	view, err := s.brand(ctx, func(b Brand) (brandapi.Settings, error) {
		return b.PutLogo(ctx, req.Params.BasedOn, brandapi.LogoKind(req.Kind), req.Body)
	})
	if err != nil {
		return nil, err
	}
	return operator.PutBrandingLogo200JSONResponse(view), nil
}

// RemoveBrandingLogo empties a logo slot.
func (s *Server) RemoveBrandingLogo(
	ctx context.Context,
	req operator.RemoveBrandingLogoRequestObject,
) (operator.RemoveBrandingLogoResponseObject, error) {
	if err := logoSlot(string(req.Kind)); err != nil {
		return nil, err
	}
	view, err := s.brand(ctx, func(b Brand) (brandapi.Settings, error) {
		return b.RemoveLogo(ctx, req.Params.BasedOn, brandapi.LogoKind(req.Kind))
	})
	if err != nil {
		return nil, err
	}
	return operator.RemoveBrandingLogo200JSONResponse(view), nil
}

// logoSlot refuses a slot the contract doesn't name before anything is
// uploaded; the generated router passes path enums through unchecked.
func logoSlot(kind string) error {
	if !slices.Contains(brandapi.LogoKinds, brandapi.LogoKind(kind)) {
		return &httpkit.Error{
			Status: http.StatusBadRequest, Slug: "invalid-request", Detail: "The logo slot must be full, icon or favicon.",
		}
	}
	return nil
}

// brand runs fn against the brand and answers with the result.
func (s *Server) brand(_ context.Context, fn func(Brand) (brandapi.Settings, error)) (operator.Branding, error) {
	if s.Branding == nil {
		return operator.Branding{}, &httpkit.Error{
			Status: http.StatusNotFound, Slug: "not-found", Detail: "Branding is not served here.",
		}
	}
	st, err := fn(s.Branding)
	if err != nil {
		return operator.Branding{}, brandFailure(err)
	}
	return brandView(st)
}

// brandView is the shared JSON view in the operator contract's type.
func brandView(st brandapi.Settings) (operator.Branding, error) {
	var out operator.Branding
	data, err := json.Marshal(st.View(BrandAssets))
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		return operator.Branding{}, fmt.Errorf("encode the brand: %w", err)
	}
	return out, nil
}

// brandFailure says what went wrong in the operator's terms.
func brandFailure(err error) error {
	var invalid *brandapi.InvalidError
	switch {
	case errors.As(err, &invalid):
		problems := invalid.Problems
		if len(problems) > maxProblems {
			problems = append(problems[:maxProblems:maxProblems], fmt.Sprintf("and %d more", len(invalid.Problems)-maxProblems))
		}
		return &httpkit.Error{Status: http.StatusUnprocessableEntity, Slug: "invalid-input", Detail: strings.Join(problems, "; ")}
	case errors.Is(err, brandapi.ErrStale):
		return &httpkit.Error{
			Status: http.StatusConflict, Slug: "state-conflict",
			Detail: "The brand has changed since it was read. Reload it and make the change again.",
		}
	case errors.Is(err, brandapi.ErrNotEditable):
		return &httpkit.Error{
			Status: http.StatusForbidden, Slug: "forbidden",
			Detail: "Branding is set by the configuration (branding.editable is false).",
		}
	case errors.Is(err, brandapi.ErrTooLarge):
		return &httpkit.Error{Status: http.StatusRequestEntityTooLarge, Slug: "request-too-large", Detail: err.Error()}
	case errors.Is(err, brandapi.ErrNotFound):
		return &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "The brand has no such logo."}
	}
	return &httpkit.Error{
		Status: http.StatusServiceUnavailable, Slug: "temporarily-unavailable",
		Detail: "The brand is temporarily unavailable.",
	}
}
