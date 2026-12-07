package policy

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Severity is how much a finding matters, as Access Analyzer grades them.
type Severity string

// Severities.
const (
	SevError      Severity = "ERROR"
	SevWarning    Severity = "SECURITY_WARNING"
	SevSuggestion Severity = "SUGGESTION"
)

// Finding is one thing validation found.
type Finding struct {
	Severity  Severity `json:"severity"`
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	Statement int      `json:"statement"` // 1-based; 0 for the document
	Sid       string   `json:"sid,omitempty"`
}

// MaxStatements and MaxDocument bound a document, as IAM's size quota does.
const (
	MaxStatements = 50
	MaxDocument   = 10240
	MaxSid        = 128
)

var (
	actionShape = regexp.MustCompile(`^[a-z*?]+:[A-Za-z*?]+$`)
	sidShape    = regexp.MustCompile(`^[A-Za-z0-9]*$`)
)

// Errors reports whether fs has an error, which refuses the document.
func Errors(fs []Finding) bool {
	return slices.ContainsFunc(fs, func(f Finding) bool { return f.Severity == SevError })
}

// Validate checks a document's text, as IAM Access Analyzer's
// ValidatePolicy does: errors refuse it; warnings and suggestions are
// advice. kind is what the document will be used as.
func Validate(text string, kind kernel.PolicyKind) (kernel.Document, []Finding) {
	fs := []Finding{}
	if len(text) > MaxDocument {
		return kernel.Document{}, append(fs, Finding{
			SevError, "TOO_LARGE",
			fmt.Sprintf("a policy may be at most %d characters", MaxDocument), 0, "",
		})
	}
	d, err := kernel.ParseDocument(text)
	if err != nil {
		return d, append(fs, Finding{SevError, "JSON_SYNTAX", err.Error(), 0, ""})
	}
	return d, append(fs, Check(d, kind)...)
}

// Check validates a parsed document.
func Check(d kernel.Document, kind kernel.PolicyKind) []Finding {
	fs := []Finding{}
	doc := func(sev Severity, code, msg string) { fs = append(fs, Finding{sev, code, msg, 0, ""}) }
	if d.Version != kernel.PolicyVersion {
		doc(SevError, "INVALID_VERSION", fmt.Sprintf("Version must be %q", kernel.PolicyVersion))
	}
	if len(d.Statement) == 0 {
		doc(SevError, "MISSING_STATEMENT", "a policy needs at least one statement")
	}
	if len(d.Statement) > MaxStatements {
		doc(SevError, "TOO_MANY_STATEMENTS", fmt.Sprintf("a policy may have at most %d statements", MaxStatements))
	}
	sids := map[string]bool{}
	for i, s := range d.Statement {
		add := func(sev Severity, code, format string, a ...any) {
			fs = append(fs, Finding{sev, code, fmt.Sprintf(format, a...), i + 1, s.Sid})
		}
		if s.Sid != "" {
			if sids[s.Sid] {
				add(SevError, "DUPLICATE_SID", "Sid %q is used twice", s.Sid)
			}
			sids[s.Sid] = true
			if !sidShape.MatchString(s.Sid) || len(s.Sid) > MaxSid {
				add(SevError, "INVALID_SID", "a Sid is letters and digits only")
			}
		}
		if s.Effect != kernel.Allow && s.Effect != kernel.Deny {
			add(SevError, "INVALID_EFFECT", "Effect must be Allow or Deny")
		}
		checkActions(s, add)
		checkResources(s, add)
		checkConditions(s, add)
		if s.Effect == kernel.Allow && kind == kernel.KindIdentity {
			if len(s.NotAction) > 0 {
				add(SevWarning, "ALLOW_WITH_NOT_ACTION", "Allow with NotAction allows every action but those listed, including ones added later")
			}
			if slices.Contains(s.Action, "*") && slices.Contains(s.Resource, "*") {
				add(SevWarning, "FULL_ACCESS", "this statement allows every action on every resource")
			} else if broad(s.Action) && slices.Contains(s.Resource, "*") {
				add(SevWarning, "BROAD_WILDCARD", "a service-wide wildcard on every resource; name the actions or resources needed")
			}
		}
	}
	return fs
}

func broad(actions []string) bool {
	return slices.ContainsFunc(actions, func(a string) bool { return a == "*" || strings.HasSuffix(a, ":*") })
}

type adder func(sev Severity, code, format string, a ...any)

func checkActions(s kernel.Statement, add adder) {
	switch {
	case len(s.Action) > 0 && len(s.NotAction) > 0:
		add(SevError, "ACTION_AND_NOT_ACTION", "a statement has Action or NotAction, not both")
	case len(s.Action) == 0 && len(s.NotAction) == 0:
		add(SevError, "MISSING_ACTION", "a statement needs Action or NotAction")
	}
	services := kernel.Services()
	for _, a := range append(slices.Clone(s.Action), s.NotAction...) {
		if a == "*" {
			continue
		}
		if !actionShape.MatchString(a) {
			add(SevError, "INVALID_ACTION", "%q is not an action such as floorplans:GetFloorPlan", a)
			continue
		}
		svc, _, _ := strings.Cut(a, ":")
		if !strings.ContainsAny(svc, "*?") && !slices.Contains(services, svc) {
			add(SevError, "UNKNOWN_SERVICE", "there is no service %q; the services are %s", svc, strings.Join(services, ", "))
			continue
		}
		if len(kernel.ExpandActions([]string{a})) == 0 {
			if strings.ContainsAny(a, "*?") {
				add(SevError, "NO_MATCHING_ACTION", "%q matches no action", a)
			} else {
				add(SevError, "UNKNOWN_ACTION", "there is no action %q; see the actions reference", a)
			}
		}
	}
}

func checkResources(s kernel.Statement, add adder) {
	if len(s.Resource) == 0 {
		add(SevError, "MISSING_RESOURCE", "a statement needs Resource; use \"*\" for every resource")
		return
	}
	services := kernel.Services()
	for _, r := range s.Resource {
		if r == "*" {
			continue
		}
		svc, _, res, ok := kernel.SRN(Substitute(r, "id")).Parts()
		switch {
		case !ok:
			add(SevError, "INVALID_SRN", "%q is not an SRN such as srn:spaceweave:places::site/lon", r)
		case !strings.ContainsAny(svc, "*?") && !slices.Contains(services, svc):
			add(SevError, "UNKNOWN_SERVICE", "there is no service %q in %q", svc, r)
		case strings.Contains(r, "?"):
			add(SevError, "UNSUPPORTED_WILDCARD", "? isn't supported in resources; use *")
		case strings.Contains(res, "${") && !strings.Contains(r, PrincipalIDVariable):
			add(SevError, "UNKNOWN_VARIABLE", "the only policy variable is %s", PrincipalIDVariable)
		}
	}
}

func checkConditions(s kernel.Statement, add adder) {
	for opName, keys := range s.Condition {
		q, op, ok := SplitOperator(opName)
		if !ok {
			add(SevError, "UNKNOWN_OPERATOR", "there is no condition operator %q", opName)
			continue
		}
		for keyName, values := range keys {
			k, ok := KeyNamed(keyName)
			switch {
			case !ok:
				add(SevError, "UNKNOWN_CONDITION_KEY", "there is no condition key %q", keyName)
				continue
			case !slices.Contains(op.For, k.Type):
				add(SevError, "MISMATCHED_TYPE", "%s doesn't apply to %s, a %s key", op.Name, k.Name, k.Type)
				continue
			case k.Type == KeyMulti && q == "":
				add(SevError, "MISSING_QUALIFIER", "%s holds several values: use ForAnyValue: or ForAllValues:", k.Name)
			case k.Type == KeyMulti && !MultiSupported(q, op.Name):
				add(SevError, "UNSUPPORTED_SET_OPERATOR", "%s:%s isn't supported; use ForAnyValue:StringEquals, "+
					"ForAllValues:StringEquals or ForAllValues:StringNotEquals", q, op.Name)
			case k.Type != KeyMulti && q != "":
				add(SevError, "UNNEEDED_QUALIFIER", "%s holds one value: drop %s:", k.Name, q)
			case len(values) == 0:
				add(SevError, "MISSING_VALUE", "%s %s needs a value", op.Name, k.Name)
			}
			for _, v := range values {
				switch k.Type {
				case KeyDate:
					if _, err := ParseDate(v); err != nil {
						add(SevError, "INVALID_DATE", "%s", err.Error())
					}
				case KeyBool:
					if v != "true" && v != "false" {
						add(SevError, "INVALID_BOOL", "Bool takes true or false, not %q", v)
					}
				}
			}
		}
	}
}

// MultiSupported reports whether a set operator over a multivalued key can
// be decided: Cedar can test a set against a list, but not each member
// against a pattern.
func MultiSupported(qualifier, op string) bool {
	return qualifier == "ForAnyValue" && op == "StringEquals" ||
		qualifier == "ForAllValues" && (op == "StringEquals" || op == "StringNotEquals")
}
