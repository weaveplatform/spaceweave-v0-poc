package sdk

// Cost is an operation's cost class, as its contract declares it. The
// server limits each caller's expensive operations far more tightly than
// its standard ones, and the client runs expensive ones one at a time.
type Cost string

// The cost classes.
const (
	CostStandard  Cost = "standard"
	CostExpensive Cost = "expensive"
)

// Operation is one REST operation of either API. Path is the full path
// template, the API's prefix included, such as /api/v1/floorplans/{id}.
type Operation struct {
	ID, API, Method, Path string
	Cost                  Cost
	// Idempotent writes may be retried with the same Idempotency-Key.
	Idempotent bool
}
