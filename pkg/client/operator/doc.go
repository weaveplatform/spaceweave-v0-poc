// Package operator is the generated Go client of the operator API,
// api/operator.openapi.yaml, served under /operator/v1; the product API's
// client is pkg/client/api. Operator authority is independent of product
// API credentials.
//
// make generate writes two files from api/codegen/operator-client*.yaml:
//   - operator_models.gen.go: the request and response models, one per schema;
//   - operator_client.gen.go: Client, whose methods return the raw
//     *http.Response, and ClientWithResponses, whose methods decode each
//     status into a typed field such as JSON200.
//
// Most callers use it through pkg/sdk, which adds auth, retries, cost
// classes and typed errors.
package operator
