package sdk

import "strings"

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

// Lookup is the operation a request for method and path (escaped, as
// url.URL.EscapedPath gives it) calls: the template that matches it with
// the most literal segments, so /api/v1/branding/theme.css is not taken
// for a parameter. A path no operation matches is a standard,
// non-idempotent call.
func Lookup(method, path string) Operation {
	segments := strings.Split(path, "/")
	best, bestLiterals := Operation{Method: method, Path: path, Cost: CostStandard}, -1
	for _, op := range templates[method] {
		if len(op.segments) != len(segments) {
			continue
		}
		literals := 0
		for i, s := range op.segments {
			switch {
			case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") && segments[i] != "":
			case s == segments[i]:
				literals++
			default:
				literals = -1
			}
			if literals < 0 {
				break
			}
		}
		if literals > bestLiterals {
			best, bestLiterals = op.Operation, literals
		}
	}
	return best
}

type template struct {
	Operation
	segments []string
}

// templates are Operations by method, each split into path segments.
var templates = func() map[string][]template {
	m := map[string][]template{}
	for _, op := range Operations {
		m[op.Method] = append(m[op.Method], template{Operation: op, segments: strings.Split(op.Path, "/")})
	}
	return m
}()
