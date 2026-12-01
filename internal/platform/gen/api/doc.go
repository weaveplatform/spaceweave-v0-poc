// Package api is the generated strict chi server of the product API, api/api.openapi.yaml, served under /api/v1; the operator API is gen/operator.
//
// server.gen.go comes from oapi-codegen (api/oapi-server-api.yaml): the
// request and response models, StrictServerInterface, the chi handler
// HandlerWithOptions, NewStrictHandlerWithOptions and the embedded spec.
// make generate rewrites it and make verify-generate fails when it is
// stale; this file is the only one written by hand.
//
// # Input and output
//
// The handler decodes HTTP requests (path, query, headers and JSON bodies)
// and writes responses through the strict server it wraps; nothing is read
// from disk.
//
// # Dependencies
//
// It imports chi, kin-openapi and oapi-codegen's runtime, and nothing of the
// application's. internal/floorplans/adapters/http implements it; the generated code is excluded from the coverage
// gate.
package api
