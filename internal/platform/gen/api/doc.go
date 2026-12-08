// Package api is the generated strict chi server of the product API, api/api.openapi.yaml, served under /api/v1; the operator API is gen/operator.
//
// make generate writes three files from api/codegen/api-server*.yaml:
//   - product_models.gen.go: the request and response models, one per schema;
//   - product_server.gen.go: StrictServerInterface, the chi handler
//     HandlerWithOptions and NewStrictHandlerWithOptions;
//   - product_openapi_spec.gen.go: GetSpec, the OpenAPI document
//     api/api.openapi.yaml embedded compressed, for request validation.
//
// make verify-generate fails when any of them is stale; doc.go is the only
// file written by hand.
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
