package operations

import (
	"context"
	"net/http"

	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	operator "github.com/weaveplatform/spaceweave/internal/platform/gen/operator"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// access runs fn once the relationship routes are known to be served, and
// converts its result into Out.
func access[Out, In any](ctx context.Context, s *Server, body bool, fn func(In) (any, error)) (Out, error) {
	var zero Out
	if s.Access == nil {
		return zero, &httpkit.Error{Status: http.StatusNotFound, Slug: "not-found", Detail: "Access is not managed here."}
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

// GetAccessSchema is the types, relations and Cedar policies.
func (s *Server) GetAccessSchema(
	ctx context.Context,
	_ operator.GetAccessSchemaRequestObject,
) (operator.GetAccessSchemaResponseObject, error) {
	out, err := access[operator.AccessSchema](ctx, s, false, func(struct{}) (any, error) {
		return s.Access.Schema(ctx)
	})
	return operator.GetAccessSchema200JSONResponse(out), err
}

// ListRelationships is the relationships the query matches.
func (s *Server) ListRelationships(
	ctx context.Context,
	req operator.ListRelationshipsRequestObject,
) (operator.ListRelationshipsResponseObject, error) {
	out, err := access[operator.RelationshipList](ctx, s, false, func(struct{}) (any, error) {
		q := idapi.TupleQuery{}
		if req.Params.Object != nil {
			q.Object = *req.Params.Object
		}
		if req.Params.Relation != nil {
			q.Relation = *req.Params.Relation
		}
		if req.Params.Subject != nil {
			q.Subject = *req.Params.Subject
		}
		ts, err := s.Access.Relationships(ctx, q)
		return map[string]any{"relationships": ts}, err //nolint:wrapcheck // access answers it
	})
	return operator.ListRelationships200JSONResponse(out), err
}

// GrantRelationship adds a relationship.
func (s *Server) GrantRelationship(
	ctx context.Context,
	_ operator.GrantRelationshipRequestObject,
) (operator.GrantRelationshipResponseObject, error) {
	out, err := access[operator.Relationship](ctx, s, true, func(in idapi.Tuple) (any, error) {
		return s.Access.Grant(ctx, in)
	})
	return operator.GrantRelationship201JSONResponse(out), err
}

// RevokeRelationship removes a relationship.
func (s *Server) RevokeRelationship(
	ctx context.Context,
	req operator.RevokeRelationshipRequestObject,
) (operator.RevokeRelationshipResponseObject, error) {
	_, err := access[struct{}](ctx, s, false, func(struct{}) (any, error) {
		p := req.Params
		return struct{}{}, s.Access.Revoke(ctx, idapi.Tuple{Object: p.Object, Relation: p.Relation, Subject: p.Subject})
	})
	return operator.RevokeRelationship204Response{}, err
}

type question struct {
	Subject    string           `json:"subject"`
	Capability idapi.Capability `json:"capability"`
	Object     string           `json:"object"`
}

// CheckAccess is whether a subject may do something to an object, and why.
func (s *Server) CheckAccess(
	ctx context.Context,
	_ operator.CheckAccessRequestObject,
) (operator.CheckAccessResponseObject, error) {
	out, err := access[operator.AccessDecision](ctx, s, true, func(q question) (any, error) {
		return s.Access.Explain(ctx, q.Subject, q.Capability, q.Object)
	})
	return operator.CheckAccess200JSONResponse(out), err
}

// ListAccessibleObjects is what a subject may do something to.
func (s *Server) ListAccessibleObjects(
	ctx context.Context,
	req operator.ListAccessibleObjectsRequestObject,
) (operator.ListAccessibleObjectsResponseObject, error) {
	out, err := access[operator.ReachList](ctx, s, false, func(struct{}) (any, error) {
		r, err := s.Access.WhatCan(ctx, req.Params.Subject, idapi.Capability(req.Params.Capability))
		return map[string]any{"reach": r}, err //nolint:wrapcheck // access answers it
	})
	return operator.ListAccessibleObjects200JSONResponse(out), err
}

// ListAccessSubjects is who may do something to an object.
func (s *Server) ListAccessSubjects(
	ctx context.Context,
	req operator.ListAccessSubjectsRequestObject,
) (operator.ListAccessSubjectsResponseObject, error) {
	out, err := access[operator.ReachList](ctx, s, false, func(struct{}) (any, error) {
		r, err := s.Access.WhoCan(ctx, req.Params.Object, idapi.Capability(req.Params.Capability))
		return map[string]any{"reach": r}, err //nolint:wrapcheck // access answers it
	})
	return operator.ListAccessSubjects200JSONResponse(out), err
}
