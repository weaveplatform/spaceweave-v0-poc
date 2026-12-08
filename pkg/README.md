# Public Go packages

Packages in this directory may be imported by other repositories. Business
implementation remains in `internal/`.

| Import suffix | Purpose |
| --- | --- |
| `pkg/client/api` | Generated product client and wire types for `/api/v1`. |
| `pkg/client/operator` | Generated installation client and wire types for `/operator/v1`. |
| `pkg/sdk` | A thin layer over both generated clients: scope, auth, retries, idempotency keys, cost classes, Problem errors, pagination, webhook verification and uploads. |

The full module prefix is `github.com/weaveplatform/spaceweave`.

## Layering

The generated packages are the reference. Every operation in the bundled
contracts (`api/api.openapi.yaml`, `api/operator.openapi.yaml`) has a
`…WithResponse` method taking and returning the contract's own types; the
method and type names are the contract's operation and schema names.
Regenerate them with `make generate` and check freshness with
`make verify-generate`; do not edit `.gen.go` files.

Each generated file is named for the API it serves and what it holds:

| File | Holds | Config |
| --- | --- | --- |
| `pkg/client/api/product_models.gen.go` | Product API models, one type per schema | `api/codegen/api-client-models.yaml` |
| `pkg/client/api/product_client.gen.go` | Product API `Client` (raw `*http.Response`) and `ClientWithResponses` (typed `JSON200`, …) | `api/codegen/api-client.yaml` |
| `pkg/client/operator/operator_models.gen.go` | Operator API models | `api/codegen/operator-client-models.yaml` |
| `pkg/client/operator/operator_client.gen.go` | Operator API `Client` and `ClientWithResponses` | `api/codegen/operator-client.yaml` |
| `pkg/sdk/sdk_operation_table.gen.go` | Every operation's method, path, cost class and idempotency, for the SDK transport | `tools/optable` |

The server side mirrors it in `internal/platform/gen/{api,operator}`:
`<api>_models.gen.go`, `<api>_server.gen.go` (the strict chi server) and
`<api>_openapi_spec.gen.go` (the OpenAPI document, embedded for request validation), with the gateway's copy of the
operation table in `internal/platform/gen/operations/gateway_operation_table.gen.go`.

`pkg/sdk` wraps no operation. `sdk.New` builds both generated clients,
`Client.API` and `Client.Operator`, over a transport that adds what every
call shares:

- **Scope.** Requests go only to the configured origin and its `/api/v1`
  and `/operator/v1` namespaces; a redirect anywhere else, or any redirect of
  a write, is not followed.
- **Auth.** A `TokenSource` is asked for the bearer token before each call.
  `sdk.WithToken` is a fixed personal (`swp_…`) or application (`swa_…`)
  token; `sdk.WithTokenSource` takes one that rotates. A request editor's
  own `Authorization` header is replaced. Writes carry the `X-Spaceweave`
  header the contracts require.
- **Retries.** Reads (GET, HEAD) are retried after a connection error and
  on 429, 502, 503 and 504, with jittered exponential backoff and
  `Retry-After` honoured, at most three attempts by default
  (`sdk.WithRetry`). A write is retried only when the contracts mark its
  operation `x-spaceweave-idempotent`, and then every attempt carries the
  same `Idempotency-Key`. No operation is marked yet, so writes are sent
  once.
- **Cost classes.** The transport looks each request up in the generated
  operation table (`sdk.Operations`, `sdk.Lookup`). An expensive operation
  (an upload, a conversion, the policy simulator, effective permissions,
  an event delivery) runs one at a time per client by default
  (`sdk.WithConcurrency`), has a five-minute timeout to a standard one's
  thirty seconds (`sdk.WithTimeout`), and is retried only on a 429 or 503
  with `Retry-After`. The server limits each caller per class too and
  answers 429 when a class's allowance is spent; see
  [Cost classes and rate limits](../README.md#cost-classes-and-rate-limits).
- **Errors.** `sdk.Check(resp, body)` is nil for a 2xx response, else a
  `*sdk.Problem` (RFC 9457) that `errors.Is` matches with `sdk.ErrInvalid`
  (400, 422), `ErrUnauthorized`, `ErrForbidden`, `ErrNotFound`,
  `ErrConflict` or `ErrRateLimited`; a 429's `Problem.Bucket` and
  `Problem.RetryAfter` say which class and for how long. `sdk.Stream` does
  the same for a raw call whose body you stream, such as a download.
- **Pages.** `sdk.Pages` walks any cursor-paginated list as an
  `iter.Seq2[T, error]`, failing with `sdk.ErrPagination` if the server
  repeats a cursor; `client.Floorplans` and `client.Events` use it.
- **Webhooks.** `sdk.VerifyWebhook` and `sdk.WebhookHandler` check an event
  subscription's deliveries; see [Events](../docs/events.md).
- **Uploads.** `client.UploadFloorplan` and `client.AttachFile` stream a
  drawing as multipart without buffering it; `client.PutLogo` sends a brand
  logo, checking its size first.

## Usage

```go
client, err := sdk.New("http://127.0.0.1:8000",
	sdk.WithToken(token), // a personal (swp_…) or application (swa_…) token
)
if err != nil {
	return err
}

r, err := client.API.GetFloorplanWithResponse(ctx, id)
if err != nil {
	return err // not answered: the connection, the scope or the context
}
if err := sdk.Check(r.HTTPResponse, r.Body); errors.Is(err, sdk.ErrNotFound) {
	return fmt.Errorf("no floorplan %s", id)
} else if err != nil {
	return err
}
fmt.Println(r.JSON200.Status)

groups, err := client.Operator.ListGroupsWithResponse(ctx)
if err != nil {
	return err
}
if err := sdk.Check(groups.HTTPResponse, groups.Body); err != nil {
	return err
}
for _, g := range groups.JSON200.Groups {
	fmt.Println(g.Name)
}

for plan, err := range client.Floorplans(ctx, nil) {
	if err != nil {
		return err
	}
	fmt.Println(plan.Id)
}
```

The token's groups and policies decide what it may do on either API; see
[Sign-in, roles and tokens](../docs/identity.md). Signing in and out
(`/api/v1/session`) only set a browser's session cookie, so SDK callers use
a token instead. Callers close the body of a streamed download.
