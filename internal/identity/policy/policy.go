// Package policy is the IAM-shaped policy language: the documents
// Spaceweave manages, the condition keys and operators, validation in the
// manner of IAM Access Analyzer, and the coarse summary a page uses to
// decide what to offer. Deciding a request is authz's, with Cedar.
//
// It does no I/O and imports only the standard library and kernel.
package policy

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// The condition keys and operators are published by the module's api, so
// the action reference can list them.
type (
	KeyType  = api.KeyType
	Key      = api.Key
	Operator = api.Operator
)

// Key types.
const (
	KeyString = api.KeyString
	KeyDate   = api.KeyDate
	KeyBool   = api.KeyBool
	KeyMulti  = api.KeyMulti
)

// Keys and Operators are the api's.
var (
	Keys      = api.ConditionKeys
	Operators = api.ConditionOperators
)

// KeyNamed is the key with that name, compared without regard to case as
// IAM compares key names.
func KeyNamed(name string) (Key, bool) {
	i := slices.IndexFunc(Keys, func(k Key) bool { return strings.EqualFold(k.Name, name) })
	if i < 0 {
		return Key{}, false
	}
	return Keys[i], true
}

// Qualifiers are the set operators a multivalued key needs, as in IAM.
var Qualifiers = []string{"ForAnyValue", "ForAllValues"}

// SplitOperator reads "ForAnyValue:StringEquals" into its qualifier and
// operator.
func SplitOperator(s string) (qualifier string, op Operator, ok bool) {
	name := s
	if q, rest, found := strings.Cut(s, ":"); found {
		qualifier, name = q, rest
		if !slices.Contains(Qualifiers, q) {
			return "", Operator{}, false
		}
	}
	i := slices.IndexFunc(Operators, func(o Operator) bool { return o.Name == name })
	if i < 0 {
		return "", Operator{}, false
	}
	return qualifier, Operators[i], true
}

// PrincipalIDVariable is the one policy variable: the caller's id, as
// ${aws:username} in IAM.
const PrincipalIDVariable = "${sw:PrincipalId}"

// Substitute puts the caller's id into a resource pattern.
func Substitute(pattern, principalID string) string {
	return strings.ReplaceAll(pattern, PrincipalIDVariable, principalID)
}

// ErrDate is a condition value that isn't a date.
var ErrDate = errors.New("invalid date")

// ParseDate reads a condition date: RFC 3339, or a date alone.
func ParseDate(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return t, fmt.Errorf("%w: %q is not a date such as 2026-12-01T09:00:00Z", ErrDate, s)
	}
	return t, nil
}

// StatementActions are the catalogue actions a statement names: those its
// Action matches, or all but those its NotAction matches.
func StatementActions(s kernel.Statement) []kernel.Action {
	if len(s.NotAction) > 0 {
		not := kernel.ExpandActions(s.NotAction)
		var out []kernel.Action
		for _, d := range kernel.Catalogue {
			if !slices.Contains(not, d.Action) {
				out = append(out, d.Action)
			}
		}
		return out
	}
	return kernel.ExpandActions(s.Action)
}

// Coarse is every action some identity policy allows somewhere, in
// catalogue order, ignoring resources, conditions and denies: what a page
// may offer, and what a route checks before deciding.
func Coarse(ps []kernel.Policy) []kernel.Action {
	var allowed []kernel.Action
	for _, p := range ps {
		if p.Kind != kernel.KindIdentity {
			continue
		}
		for _, s := range p.Document.Statement {
			if s.Effect == kernel.Allow {
				allowed = append(allowed, StatementActions(s)...)
			}
		}
	}
	out := []kernel.Action{}
	for _, d := range kernel.Catalogue {
		if slices.Contains(allowed, d.Action) {
			out = append(out, d.Action)
		}
	}
	return out
}

// CapabilitiesOf are the capabilities all of whose actions are in actions:
// the old roles' words for what a principal's policies amount to.
func CapabilitiesOf(actions []kernel.Action) []kernel.Capability {
	out := []kernel.Capability{}
	for _, c := range kernel.Capabilities {
		if !slices.ContainsFunc(kernel.ExpandActions(kernel.CapabilityActions[c]), func(a kernel.Action) bool {
			return !slices.Contains(actions, a)
		}) {
			out = append(out, c)
		}
	}
	return out
}
