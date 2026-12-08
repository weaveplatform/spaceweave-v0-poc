// Package api is the generated Go client of the product API, api/api.openapi.yaml,
// served under /api/v1; the operator API's client is pkg/client/operator.
//
// make generate writes two files from api/codegen/api-client*.yaml:
//   - product_models.gen.go: the request and response models, one per schema;
//   - product_client.gen.go: Client, whose methods return the raw
//     *http.Response, and ClientWithResponses, whose methods decode each
//     status into a typed field such as JSON200.
//
// Most callers use it through pkg/sdk, which adds auth, retries, cost
// classes and typed errors.
package api
