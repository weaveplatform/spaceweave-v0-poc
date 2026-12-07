package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// PolicyVersion is the grammar version every document names, as IAM's
// "2012-10-17".
const PolicyVersion = "2026-12-01"

// Document is a policy in IAM's JSON grammar: a version and statements.
// Its keys are PascalCase, as IAM's are, so a policy copied from AWS
// documentation reads the same.
//
//nolint:tagliatelle // the grammar's keys are IAM's
type Document struct {
	Version   string      `json:"Version"`
	Statement []Statement `json:"Statement"`
}

// Statement is one rule. Exactly one of Action and NotAction is set, and
// Resource is required, as in IAM.
//
//nolint:tagliatelle // the grammar's keys are IAM's
type Statement struct {
	Sid       string                `json:"Sid,omitempty"`
	Effect    Effect                `json:"Effect"`
	Action    StringList            `json:"Action,omitempty"`
	NotAction StringList            `json:"NotAction,omitempty"`
	Resource  StringList            `json:"Resource,omitempty"`
	Condition map[string]Conditions `json:"Condition,omitempty"`
}

// Conditions are one operator's keys and the values each must meet.
type Conditions map[string]StringList

// Effect is Allow or Deny.
type Effect string

// Effects.
const (
	Allow Effect = "Allow"
	Deny  Effect = "Deny"
)

// StringList is a JSON string or list of strings, as IAM allows for
// Action, Resource and condition values; booleans are kept as text.
type StringList []string

// UnmarshalJSON takes a string, a boolean or a list of them.
func (l *StringList) UnmarshalJSON(b []byte) error {
	var one any
	if err := json.Unmarshal(b, &one); err != nil {
		return err //nolint:wrapcheck // the decoder's own words
	}
	switch v := one.(type) {
	case string:
		*l = StringList{v}
	case bool:
		*l = StringList{fmt.Sprint(v)}
	case []any:
		out := make(StringList, 0, len(v))
		for _, x := range v {
			switch s := x.(type) {
			case string:
				out = append(out, s)
			case bool:
				out = append(out, fmt.Sprint(s))
			default:
				return errNotStrings
			}
		}
		*l = out
	default:
		return errNotStrings
	}
	return nil
}

var errNotStrings = errors.New("must be a string or a list of strings")

// ErrPolicyJSON is a policy with more than one JSON value.
var ErrPolicyJSON = errors.New("the policy has more than one JSON value")

// ParseDocument reads a policy document, refusing fields the grammar
// doesn't have, so a misspelt "Resources" is an error rather than a
// statement that applies everywhere.
func ParseDocument(text string) (Document, error) {
	var d Document
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, fmt.Errorf("the policy isn't valid JSON for the grammar: %w", err)
	}
	if dec.More() {
		return d, ErrPolicyJSON
	}
	return d, nil
}

// PolicyKind is how a policy takes part in a decision.
type PolicyKind string

// Policy kinds.
const (
	// KindIdentity policies grant: attached to the principal, to a group
	// it is in, or inline on either.
	KindIdentity PolicyKind = "identity"
	// KindBoundary is the principal's permissions boundary: a ceiling.
	KindBoundary PolicyKind = "boundary"
	// KindGuardrail policies are ceilings over everyone for resources under
	// the place they are attached to, as service control policies are.
	KindGuardrail PolicyKind = "guardrail"
)

// Policy is a document as a decision uses it: where it came from, so a
// reason can name it, and how it applies.
type Policy struct {
	// SRN names the managed policy, or the principal holding an inline one.
	SRN SRN `json:"srn"`
	// Name is the policy's name, or the inline policy's.
	Name    string     `json:"name"`
	Version string     `json:"version,omitempty"`
	Kind    PolicyKind `json:"kind"`
	// Via is how the principal holds it: "attached", "inline", "group:<id>"
	// or "group:<id>:inline", "setting" or "token".
	Via      string   `json:"via"`
	Document Document `json:"-"`
	// Target is where a guardrail is attached: the organisation's or a
	// site's SRN.
	Target SRN `json:"target,omitempty"`
}

// Outcome is how a request was decided, in the IAM policy simulator's
// words.
type Outcome string

// Outcomes.
const (
	Allowed      Outcome = "allowed"
	ExplicitDeny Outcome = "explicitDeny"
	ImplicitDeny Outcome = "implicitDeny"
)

// Reason is one statement that decided a request.
type Reason struct {
	PolicySRN SRN        `json:"policySrn"`
	Policy    string     `json:"policy"`
	Version   string     `json:"version,omitempty"`
	Kind      PolicyKind `json:"kind"`
	Via       string     `json:"via,omitempty"`
	Sid       string     `json:"sid"`
	Effect    Effect     `json:"effect"`
	// Ceiling marks a boundary or guardrail that didn't allow the request:
	// it denied implicitly, by not saying yes.
	Ceiling bool `json:"ceiling,omitempty"`
}

// Decision is the answer to one authorization question.
type Decision struct {
	Outcome Outcome  `json:"outcome"`
	Reasons []Reason `json:"reasons"`
}

// Allowed reports whether the request may go ahead.
func (d Decision) Allowed() bool { return d.Outcome == Allowed }

// Authorizer decides requests. Identity implements it; other modules only
// ask.
type Authorizer interface {
	Authorize(ctx context.Context, a Action, resource SRN) (Decision, error)
	Places(ctx context.Context) (PlaceTree, error)
}

type authorizerKey struct{}

// WithAuthorizer is ctx carrying a.
func WithAuthorizer(ctx context.Context, a Authorizer) context.Context {
	return context.WithValue(ctx, authorizerKey{}, a)
}

// AuthorizerFrom is the authorizer ctx carries.
func AuthorizerFrom(ctx context.Context) (Authorizer, bool) {
	a, ok := ctx.Value(authorizerKey{}).(Authorizer)
	return a, ok
}

// Filter keeps the items the request's principal may use action on. With
// no authorizer (a command, or a module's own test) nothing is filtered;
// an authorizer's error is returned, so a list is never shown unfiltered
// by mistake.
func Filter[T any](ctx context.Context, a Action, items []T, srnOf func(PlaceTree, T) SRN) ([]T, error) {
	az, ok := AuthorizerFrom(ctx)
	if !ok {
		return items, nil
	}
	tree, err := az.Places(ctx)
	if err != nil {
		return nil, fmt.Errorf("places: %w", err)
	}
	out := make([]T, 0, len(items))
	for _, it := range items {
		d, err := az.Authorize(ctx, a, srnOf(tree, it))
		if err != nil {
			return nil, fmt.Errorf("authorize: %w", err)
		}
		if d.Allowed() {
			out = append(out, it)
		}
	}
	return out, nil
}
