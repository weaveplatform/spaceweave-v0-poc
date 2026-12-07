package operations

import (
	"context"
	"net/http"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// iam runs fn after checking policies are administered here, decoding the
// body into In when it has one, and converts its result into Out.
func iam[Out, In any](ctx context.Context, s *Server, body bool, fn func(In) (any, error)) (Out, error) {
	var zero Out
	if s.Access == nil {
		return zero, &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "Policies are not managed here."}
	}
	var in In
	if body {
		if err := decodeStrict(ctx, &in); err != nil {
			return zero, err
		}
	}
	v, err := fn(in)
	if err != nil {
		return zero, identityFailure(err)
	}
	return as[Out](v)
}

func ref[T ~string](t T, id string) idapi.PrincipalRef {
	return idapi.PrincipalRef{Type: idapi.PrincipalType(t), ID: id}
}

// ListPolicies is every managed policy, filtered by type and kind.
func (s *Server) ListPolicies(ctx context.Context, req operator.ListPoliciesRequestObject) (operator.ListPoliciesResponseObject, error) {
	out, err := iam[operator.PolicyList](ctx, s, false, func(struct{}) (any, error) {
		q := idapi.PolicyQuery{}
		if req.Params.Type != nil {
			q.Type = idapi.PolicyType(*req.Params.Type)
		}
		if req.Params.Kind != nil {
			q.Kind = kernel.PolicyKind(*req.Params.Kind)
		}
		ps, err := s.Access.Policies(ctx, q)
		return map[string]any{"policies": ps}, err //nolint:wrapcheck // iam answers it
	})
	return operator.ListPolicies200JSONResponse(out), err
}

// CreatePolicy writes a customer-managed policy.
func (s *Server) CreatePolicy(ctx context.Context, _ operator.CreatePolicyRequestObject) (operator.CreatePolicyResponseObject, error) {
	out, err := iam[operator.ManagedPolicy](ctx, s, true, func(in idapi.PolicyInput) (any, error) {
		return s.Access.CreatePolicy(ctx, in)
	})
	return operator.CreatePolicy201JSONResponse(out), err
}

// GetPolicy is one managed policy.
func (s *Server) GetPolicy(ctx context.Context, req operator.GetPolicyRequestObject) (operator.GetPolicyResponseObject, error) {
	out, err := iam[operator.ManagedPolicy](ctx, s, false, func(struct{}) (any, error) {
		return s.Access.Policy(ctx, req.PolicyId)
	})
	return operator.GetPolicy200JSONResponse(out), err
}

// DeletePolicy deletes a customer-managed policy nothing uses.
func (s *Server) DeletePolicy(ctx context.Context, req operator.DeletePolicyRequestObject) (operator.DeletePolicyResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DeletePolicy(ctx, req.PolicyId)
	})
	return operator.DeletePolicy204Response{}, err
}

// ListPolicyVersions is a policy's versions.
func (s *Server) ListPolicyVersions(
	ctx context.Context, req operator.ListPolicyVersionsRequestObject,
) (operator.ListPolicyVersionsResponseObject, error) {
	out, err := iam[operator.PolicyVersionList](ctx, s, false, func(struct{}) (any, error) {
		vs, err := s.Access.PolicyVersions(ctx, req.PolicyId)
		return map[string]any{"versions": vs}, err //nolint:wrapcheck // iam answers it
	})
	return operator.ListPolicyVersions200JSONResponse(out), err
}

// CreatePolicyVersion adds a version.
func (s *Server) CreatePolicyVersion(
	ctx context.Context, req operator.CreatePolicyVersionRequestObject,
) (operator.CreatePolicyVersionResponseObject, error) {
	out, err := iam[operator.PolicyVersion](ctx, s, true, func(in operator.PolicyVersionInput) (any, error) {
		return s.Access.CreatePolicyVersion(ctx, req.PolicyId, in.Document, in.SetAsDefault != nil && *in.SetAsDefault)
	})
	return operator.CreatePolicyVersion201JSONResponse(out), err
}

// GetPolicyVersion is one version.
func (s *Server) GetPolicyVersion(
	ctx context.Context, req operator.GetPolicyVersionRequestObject,
) (operator.GetPolicyVersionResponseObject, error) {
	out, err := iam[operator.PolicyVersion](ctx, s, false, func(struct{}) (any, error) {
		return s.Access.PolicyVersion(ctx, req.PolicyId, req.VersionId)
	})
	return operator.GetPolicyVersion200JSONResponse(out), err
}

// DeletePolicyVersion deletes a version other than the default.
func (s *Server) DeletePolicyVersion(
	ctx context.Context, req operator.DeletePolicyVersionRequestObject,
) (operator.DeletePolicyVersionResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DeletePolicyVersion(ctx, req.PolicyId, req.VersionId)
	})
	return operator.DeletePolicyVersion204Response{}, err
}

// SetDefaultPolicyVersion puts a version in force.
func (s *Server) SetDefaultPolicyVersion(
	ctx context.Context, req operator.SetDefaultPolicyVersionRequestObject,
) (operator.SetDefaultPolicyVersionResponseObject, error) {
	out, err := iam[operator.ManagedPolicy](ctx, s, true, func(in operator.DefaultVersionInput) (any, error) {
		return s.Access.SetDefaultPolicyVersion(ctx, req.PolicyId, in.Version)
	})
	return operator.SetDefaultPolicyVersion200JSONResponse(out), err
}

// ListEntitiesForPolicy is what a policy is attached to.
func (s *Server) ListEntitiesForPolicy(
	ctx context.Context, req operator.ListEntitiesForPolicyRequestObject,
) (operator.ListEntitiesForPolicyResponseObject, error) {
	out, err := iam[operator.PolicyEntityList](ctx, s, false, func(struct{}) (any, error) {
		es, err := s.Access.PolicyEntities(ctx, req.PolicyId)
		return map[string]any{"entities": es}, err //nolint:wrapcheck // iam answers it
	})
	return operator.ListEntitiesForPolicy200JSONResponse(out), err
}

// ValidatePolicy checks a document.
func (s *Server) ValidatePolicy(ctx context.Context, _ operator.ValidatePolicyRequestObject) (operator.ValidatePolicyResponseObject, error) {
	out, err := iam[operator.ValidationResult](ctx, s, true, func(in operator.ValidationInput) (any, error) {
		kind := kernel.KindIdentity
		if in.Kind != nil {
			kind = kernel.PolicyKind(*in.Kind)
		}
		fs, err := s.Access.ValidatePolicy(ctx, in.Document, kind)
		return map[string]any{"findings": fs}, err //nolint:wrapcheck // iam answers it
	})
	return operator.ValidatePolicy200JSONResponse(out), err
}

// GetPrincipalPermissions is a principal's policies.
func (s *Server) GetPrincipalPermissions(
	ctx context.Context, req operator.GetPrincipalPermissionsRequestObject,
) (operator.GetPrincipalPermissionsResponseObject, error) {
	out, err := iam[operator.Permissions](ctx, s, false, func(struct{}) (any, error) {
		return s.Access.Permissions(ctx, ref(req.PrincipalType, req.PrincipalId))
	})
	return operator.GetPrincipalPermissions200JSONResponse(out), err
}

// AttachPrincipalPolicy attaches a managed policy.
func (s *Server) AttachPrincipalPolicy(
	ctx context.Context, req operator.AttachPrincipalPolicyRequestObject,
) (operator.AttachPrincipalPolicyResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.AttachPolicy(ctx, ref(req.PrincipalType, req.PrincipalId), req.PolicyId)
	})
	return operator.AttachPrincipalPolicy204Response{}, err
}

// DetachPrincipalPolicy detaches one.
func (s *Server) DetachPrincipalPolicy(
	ctx context.Context, req operator.DetachPrincipalPolicyRequestObject,
) (operator.DetachPrincipalPolicyResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DetachPolicy(ctx, ref(req.PrincipalType, req.PrincipalId), req.PolicyId)
	})
	return operator.DetachPrincipalPolicy204Response{}, err
}

// PutPrincipalPolicy adds or replaces an inline policy.
func (s *Server) PutPrincipalPolicy(
	ctx context.Context, req operator.PutPrincipalPolicyRequestObject,
) (operator.PutPrincipalPolicyResponseObject, error) {
	out, err := iam[operator.InlinePolicy](ctx, s, true, func(in operator.InlinePolicyInput) (any, error) {
		return s.Access.PutInlinePolicy(ctx, ref(req.PrincipalType, req.PrincipalId), req.PolicyName, in.Document)
	})
	return operator.PutPrincipalPolicy200JSONResponse(out), err
}

// DeletePrincipalPolicy deletes an inline policy.
func (s *Server) DeletePrincipalPolicy(
	ctx context.Context, req operator.DeletePrincipalPolicyRequestObject,
) (operator.DeletePrincipalPolicyResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DeleteInlinePolicy(ctx, ref(req.PrincipalType, req.PrincipalId), req.PolicyName)
	})
	return operator.DeletePrincipalPolicy204Response{}, err
}

// PutPermissionsBoundary sets a boundary.
func (s *Server) PutPermissionsBoundary(
	ctx context.Context, req operator.PutPermissionsBoundaryRequestObject,
) (operator.PutPermissionsBoundaryResponseObject, error) {
	_, err := iam[struct{}](ctx, s, true, func(in operator.BoundaryInput) (any, error) {
		return struct{}{}, s.Access.PutBoundary(ctx, ref(req.PrincipalType, req.PrincipalId), in.PolicyId)
	})
	return operator.PutPermissionsBoundary204Response{}, err
}

// DeletePermissionsBoundary removes it.
func (s *Server) DeletePermissionsBoundary(
	ctx context.Context, req operator.DeletePermissionsBoundaryRequestObject,
) (operator.DeletePermissionsBoundaryResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DeleteBoundary(ctx, ref(req.PrincipalType, req.PrincipalId))
	})
	return operator.DeletePermissionsBoundary204Response{}, err
}

// GetLastAccessed is the access advisor.
func (s *Server) GetLastAccessed(ctx context.Context, req operator.GetLastAccessedRequestObject) (operator.GetLastAccessedResponseObject, error) {
	out, err := iam[operator.LastAccessedList](ctx, s, false, func(struct{}) (any, error) {
		as, err := s.Access.LastAccessed(ctx, ref(req.PrincipalType, req.PrincipalId))
		return map[string]any{"accessed": as}, err //nolint:wrapcheck // iam answers it
	})
	return operator.GetLastAccessed200JSONResponse(out), err
}

// ListGuardrails is every guardrail attachment.
func (s *Server) ListGuardrails(ctx context.Context, _ operator.ListGuardrailsRequestObject) (operator.ListGuardrailsResponseObject, error) {
	out, err := iam[operator.GuardrailList](ctx, s, false, func(struct{}) (any, error) {
		gs, err := s.Access.Guardrails(ctx)
		return map[string]any{"guardrails": gs}, err //nolint:wrapcheck // iam answers it
	})
	return operator.ListGuardrails200JSONResponse(out), err
}

// AttachGuardrail attaches one.
func (s *Server) AttachGuardrail(ctx context.Context, _ operator.AttachGuardrailRequestObject) (operator.AttachGuardrailResponseObject, error) {
	out, err := iam[operator.Guardrail](ctx, s, true, func(in operator.GuardrailInput) (any, error) {
		return s.Access.AttachGuardrail(ctx, in.PolicyId, kernel.SRN(in.Target))
	})
	return operator.AttachGuardrail201JSONResponse(out), err
}

// DetachGuardrail detaches one.
func (s *Server) DetachGuardrail(ctx context.Context, req operator.DetachGuardrailRequestObject) (operator.DetachGuardrailResponseObject, error) {
	_, err := iam[struct{}](ctx, s, false, func(struct{}) (any, error) {
		return struct{}{}, s.Access.DetachGuardrail(ctx, req.PolicyId, kernel.SRN(req.Params.Target))
	})
	return operator.DetachGuardrail204Response{}, err
}
