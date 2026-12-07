package policy_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/policy"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func codes(fs []policy.Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Code)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestUnitValidate(t *testing.T) {
	t.Parallel()
	const v = `"Version":"2026-12-01"`
	for name, c := range map[string]struct {
		doc   string
		kind  kernel.PolicyKind
		codes string
	}{
		"clean":          {`{` + v + `,"Statement":[{"Sid":"A","Effect":"Allow","Action":"floorplans:GetFloorPlan","Resource":"srn:spaceweave:floorplans::site/lon/*"}]}`, kernel.KindIdentity, ""},
		"not json":       {`{`, kernel.KindIdentity, "JSON_SYNTAX"},
		"unknown field":  {`{` + v + `,"Statement":[{"Effect":"Allow","Action":"*","Resources":"*"}]}`, kernel.KindIdentity, "JSON_SYNTAX"},
		"two values":     {`{` + v + `,"Statement":[]} {}`, kernel.KindIdentity, "JSON_SYNTAX"},
		"bad list":       {`{` + v + `,"Statement":[{"Effect":"Allow","Action":[1],"Resource":"*"}]}`, kernel.KindIdentity, "JSON_SYNTAX"},
		"bad scalar":     {`{` + v + `,"Statement":[{"Effect":"Allow","Action":1,"Resource":"*"}]}`, kernel.KindIdentity, "JSON_SYNTAX"},
		"version":        {`{"Version":"2012-10-17","Statement":[]}`, kernel.KindIdentity, "INVALID_VERSION MISSING_STATEMENT"},
		"effect and sid": {`{` + v + `,"Statement":[{"Sid":"a-b","Effect":"Maybe","Action":"*","Resource":"*"},{"Sid":"a-b","Effect":"Deny","Action":"*","Resource":"*"}]}`, kernel.KindIdentity, "DUPLICATE_SID INVALID_EFFECT INVALID_SID INVALID_SID"},
		"actions": {`{` + v + `,"Statement":[{"Effect":"Deny","Action":["floorplans:Nope","nope:Get","bad action","floorplans:Zz*"],"NotAction":"*","Resource":"*"},` +
			`{"Effect":"Deny","Resource":"*"}]}`, kernel.KindIdentity, "ACTION_AND_NOT_ACTION INVALID_ACTION MISSING_ACTION NO_MATCHING_ACTION UNKNOWN_ACTION UNKNOWN_SERVICE"},
		"resources": {`{` + v + `,"Statement":[{"Effect":"Deny","Action":"*","Resource":["arn:aws:s3:::x","srn:spaceweave:nope::x","srn:spaceweave:places::site/?","srn:spaceweave:places::user/${aws:username}"]},` +
			`{"Effect":"Deny","Action":"*"}]}`, kernel.KindIdentity, "INVALID_SRN MISSING_RESOURCE UNKNOWN_SERVICE UNKNOWN_VARIABLE UNSUPPORTED_WILDCARD"},
		"conditions": {
			`{` + v + `,"Statement":[{"Effect":"Deny","Action":"*","Resource":"*","Condition":{` +
				`"NumericEquals":{"sw:CurrentTime":"1"},"StringEquals":{"sw:Nope":"x","sw:PrincipalGroups":"a","sw:AuthMethod":[]},` +
				`"Bool":{"sw:CurrentTime":"true","sw:SecureTransport":"maybe"},"DateLessThan":{"sw:CurrentTime":"soon"},` +
				`"ForAnyValue:StringEquals":{"sw:AuthMethod":"x"},"ForAnyValue:StringLike":{"sw:PrincipalGroups":"a*"},"Sometimes:StringEquals":{"sw:AuthMethod":"x"}}}]}`,
			kernel.KindIdentity, "INVALID_BOOL INVALID_DATE MISMATCHED_TYPE MISSING_QUALIFIER MISSING_VALUE UNKNOWN_CONDITION_KEY UNKNOWN_OPERATOR UNKNOWN_OPERATOR UNNEEDED_QUALIFIER UNSUPPORTED_SET_OPERATOR",
		},
		"warnings": {`{` + v + `,"Statement":[{"Effect":"Allow","Action":"*","Resource":"*"},{"Effect":"Allow","Action":"places:*","Resource":"*"},` +
			`{"Effect":"Allow","NotAction":"identity:*","Resource":"srn:spaceweave:places::site/x"}]}`, kernel.KindIdentity, "ALLOW_WITH_NOT_ACTION BROAD_WILDCARD FULL_ACCESS"},
		"guardrail allow all is fine": {`{` + v + `,"Statement":[{"Effect":"Allow","Action":"*","Resource":"*"}]}`, kernel.KindGuardrail, ""},
		"booleans": {`{` + v + `,"Statement":[{"Effect":"Deny","Action":"*","Resource":"*","Condition":{"Bool":{"sw:SecureTransport":false},` +
			`"DateGreaterThan":{"sw:CurrentTime":["2026-12-01",true]}}}]}`, kernel.KindIdentity, "INVALID_DATE"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, fs := policy.Validate(c.doc, c.kind)
			if got := codes(fs); got != c.codes {
				t.Errorf("codes %q, want %q: %+v", got, c.codes, fs)
			}
		})
	}
	_, fs := policy.Validate(strings.Repeat(" ", policy.MaxDocument+1), kernel.KindIdentity)
	if codes(fs) != "TOO_LARGE" || !policy.Errors(fs) {
		t.Errorf("large %+v", fs)
	}
	many := kernel.Document{Version: kernel.PolicyVersion}
	for range policy.MaxStatements + 1 {
		many.Statement = append(many.Statement, kernel.Statement{Effect: kernel.Deny, Action: kernel.StringList{"*"}, Resource: kernel.StringList{"*"}})
	}
	if !strings.Contains(codes(policy.Check(many, kernel.KindIdentity)), "TOO_MANY_STATEMENTS") {
		t.Error("too many statements passed")
	}
}

func TestUnitStatementActionsAndCoarse(t *testing.T) {
	t.Parallel()
	not := policy.StatementActions(kernel.Statement{NotAction: kernel.StringList{"identity:*", "places:*", "floorplans:*", "events:*"}})
	if !slices.Equal(not, []kernel.Action{kernel.UpdateBranding, kernel.GetRuntimeDiagnostics}) {
		t.Errorf("NotAction %v", not)
	}
	if got := policy.StatementActions(kernel.Statement{Action: kernel.StringList{"FLOORPLANS:approve*"}}); !slices.Equal(got, []kernel.Action{kernel.ApproveFloorPlan}) {
		t.Errorf("case-insensitive %v", got)
	}
	ps := []kernel.Policy{
		{Kind: kernel.KindIdentity, Document: kernel.CapabilityDocument([]kernel.Capability{kernel.PlansView, kernel.TokensOwn})},
		{Kind: kernel.KindIdentity, Document: kernel.Document{Statement: []kernel.Statement{{Effect: kernel.Deny, Action: kernel.StringList{"*"}}}}},
		{Kind: kernel.KindBoundary, Document: kernel.CapabilityDocument([]kernel.Capability{kernel.IdentityManage})},
	}
	coarse := policy.Coarse(ps)
	if !slices.Contains(coarse, kernel.GetFloorPlan) || !slices.Contains(coarse, kernel.CreatePersonalToken) || slices.Contains(coarse, kernel.ListUsers) {
		t.Errorf("coarse %v", coarse)
	}
	if got := policy.CapabilitiesOf(coarse); !slices.Equal(got, []kernel.Capability{kernel.PlansView, kernel.TokensOwn}) {
		t.Errorf("capabilities %v", got)
	}
	if kernel.CapabilityDocument([]kernel.Capability{kernel.TokensOwn}).Statement[0].Sid != "TokensOwn" {
		t.Error("sid")
	}
}

func TestUnitManagedPolicies(t *testing.T) {
	t.Parallel()
	for _, m := range policy.ManagedPolicies {
		if fs := policy.Check(m.Document, m.Kind); policy.Errors(fs) {
			t.Errorf("%s: %+v", m.Name, fs)
		}
		if !strings.HasPrefix(string(m.SRN()), "srn:spaceweave:identity:spaceweave:policy/") {
			t.Errorf("%s srn %s", m.Name, m.SRN())
		}
	}
	if _, ok := policy.ManagedNamed("Nope"); ok {
		t.Error("Nope is managed")
	}
	if len(policy.BuiltInGroupPolicies("editor")) != 2 || policy.BuiltInGroupPolicies("leads") != nil {
		t.Error("built-in groups")
	}
	if _, _, ok := policy.SplitOperator("StringEquals"); !ok {
		t.Error("StringEquals")
	}
	if _, err := policy.ParseDate("2026-12-01T09:00:00Z"); err != nil {
		t.Error(err)
	}
	if policy.Substitute("user/${sw:PrincipalId}", "raj") != "user/raj" {
		t.Error("substitute")
	}
	if !policy.MultiSupported("ForAllValues", "StringNotEquals") || policy.MultiSupported("ForAnyValue", "StringLike") {
		t.Error("multi")
	}
}
