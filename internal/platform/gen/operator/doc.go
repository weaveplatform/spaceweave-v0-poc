// Package operator is the generated strict chi server of the operator API, api/operator.openapi.yaml, served under /operator/v1; the product API is gen/api.
//
// make generate writes three files from api/codegen/operator-server*.yaml:
//   - operator_models.gen.go: the request and response models, one per schema;
//   - operator_server.gen.go: StrictServerInterface, the chi handler
//     HandlerWithOptions and NewStrictHandlerWithOptions;
//   - operator_openapi_spec.gen.go: GetSpec, the OpenAPI document
//     api/operator.openapi.yaml embedded compressed, for request validation.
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
// application's. internal/gateway/operations implements it; the generated code is excluded from the coverage
// gate.
package operator
