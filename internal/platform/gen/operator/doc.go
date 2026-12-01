// Package operator is the generated strict chi server of the operator API, api/operator.openapi.yaml, served under /operator/v1; the product API is gen/api.
//
// server.gen.go comes from oapi-codegen (api/oapi-server-operator.yaml): the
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
// application's. internal/gateway/operations implements it; the generated code is excluded from the coverage
// gate.
package operator
