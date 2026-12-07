package authz

import (
	"strings"
	"testing"
	"time"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/types"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

func graph() *core.Graph {
	return core.Build(core.Relations(core.BuiltInRoles()), []api.Tuple{
		{Object: "site:s", Relation: api.RelParent, Subject: api.OrganisationObject},
		{Object: "plan:p", Relation: api.RelParent, Subject: "site:s"},
		{Object: "group:g", Relation: api.RelMember, Subject: "user:u"},
		{Object: "site:s", Relation: api.RoleEditor, Subject: "group:g#member"},
		{Object: "plan:d", Relation: api.RelOwner, Subject: "user:o"},
		{Object: api.OrganisationObject, Relation: api.RoleAdministrator, Subject: api.Anyone},
	}, time.Now())
}

func TestUnitPolicies(t *testing.T) {
	set, err := Policies()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Map()) != len(api.Capabilities)+2 {
		t.Fatalf("%d policies", len(set.Map()))
	}
	if !strings.Contains(Text(), `forbid (principal is Anonymous, action, resource)`) {
		t.Fatal("no anonymous guardrail")
	}
}

func TestUnitCheck(t *testing.T) {
	set, _ := Policies()
	a := New(set, graph())
	for _, c := range []struct {
		subject, object, status string
		c                       api.Capability
		allowed                 bool
		policy                  string
	}{
		{"user:u", "plan:p", "", api.PlansEdit, true, "grant:plans.edit"},
		{"user:u", "site:s", "", api.PlacesManage, false, ""},
		{"user:o", "plan:d", "draft", api.PlansEdit, true, OwnerPolicy},
		{"user:o", "plan:d", "approved", api.PlansEdit, false, ""},
		{"user:x", "plan:d", "draft", api.PlansEdit, false, ""},
		// Even made an administrator by mistake, someone not signed in
		// only looks.
		{api.Anyone, "plan:p", "", api.PlansView, true, "grant:plans.view"},
		{api.Anyone, "plan:p", "", api.PlansEdit, false, AnonymousPolicy},
	} {
		d := a.Check(c.subject, c.c, c.object, api.Attrs{"status": c.status})
		if d.Allowed != c.allowed || d.Policy != c.policy || (d.Allowed && len(d.Path) == 0) {
			t.Errorf("%s %s %s: %+v", c.subject, c.c, c.object, d)
		}
	}
}

// A policy that errors is skipped by Cedar; a skipped forbid would allow
// what it was meant to stop, so any error denies.
func TestUnitErrorDenies(t *testing.T) {
	list, err := cedar.NewPolicyListFromBytes("t.cedar", []byte(`permit (principal, action, resource);
forbid (principal, action, resource) when { resource.missing == 1 };`))
	if err != nil {
		t.Fatal(err)
	}
	set := cedar.NewPolicySet()
	for i, p := range list {
		set.Add(cedar.PolicyID(string(rune('a'+i))), p)
	}
	d := New(set, graph()).Check("user:u", api.PlansView, "plan:p", nil)
	if d.Allowed || !strings.HasPrefix(d.Policy, "error: ") {
		t.Fatalf("an erroring forbid allowed %+v", d)
	}
}

func TestUnitEntities(t *testing.T) {
	e := entities{graph: graph()}
	if _, ok := e.Get(types.NewEntityUID("Nonsense", "x")); ok {
		t.Fatal("an unknown entity type was found")
	}
	got, ok := e.Get(uid("user:u"))
	if !ok || got.Parents.Len() != 1 {
		t.Fatalf("user entity %+v", got)
	}
	if node(uid("group:g#member")) != "group:g#member" || node(uid("site:s")) != "site:s" {
		t.Fatal("round trip")
	}
}
