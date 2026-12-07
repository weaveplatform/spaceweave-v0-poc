package policy

import (
	"slices"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Managed is a policy Spaceweave writes and keeps: it can be attached but
// never changed, as AWS-managed policies can't.
type Managed struct {
	Name        string
	Description string
	Kind        kernel.PolicyKind
	Document    kernel.Document
}

// SRN is the managed policy's resource name.
func (m Managed) SRN() kernel.SRN { return kernel.ManagedPolicySRN(m.Name) }

// Version is "v1": a managed policy has one version here.
const managedVersion = "v1"

// Policy is m as a decision uses it.
func (m Managed) Policy(kind kernel.PolicyKind, via string) kernel.Policy {
	return kernel.Policy{SRN: m.SRN(), Name: m.Name, Version: managedVersion, Kind: kind, Via: via, Document: m.Document}
}

func allow(sid string, actions []string, resources ...string) kernel.Statement {
	if len(resources) == 0 {
		resources = []string{"*"}
	}
	return kernel.Statement{Sid: sid, Effect: kernel.Allow, Action: actions, Resource: resources}
}

func doc(s ...kernel.Statement) kernel.Document {
	return kernel.Document{Version: kernel.PolicyVersion, Statement: s}
}

var readPlaces = []string{"places:Get*", "places:List*"}

// ManagedPolicies are the policies Spaceweave manages, after the AWS
// managed policies of the same names.
var ManagedPolicies = []Managed{
	{
		"AdministratorAccess", "Every action on every resource.", kernel.KindIdentity,
		doc(allow("AllowEverything", []string{"*"})),
	},
	{
		"ReadOnlyAccess", "Read and list everything, change nothing.", kernel.KindIdentity,
		doc(allow("ReadEverything", []string{"*:Get*", "*:List*"})),
	},
	{
		"ViewOnlyAccess", "See floor plans and places.", kernel.KindIdentity,
		doc(allow("ViewPlansAndPlaces", append([]string{"floorplans:Get*", "floorplans:List*"}, readPlaces...))),
	},
	{
		"FloorPlansFullAccess", "Everything on floor plans, and seeing places.", kernel.KindIdentity,
		doc(allow("FloorPlans", []string{"floorplans:*"}), allow("ReadPlaces", readPlaces)),
	},
	{
		"FloorPlansReviewerAccess", "See floor plans and approve or send them back.", kernel.KindIdentity,
		doc(allow("ReviewFloorPlans", []string{
			"floorplans:Get*", "floorplans:List*", "floorplans:ApproveFloorPlan",
			"floorplans:RejectFloorPlan",
		}), allow("ReadPlaces", readPlaces)),
	},
	{
		"PlacesFullAccess", "Everything on the organisation, sites, buildings and floors.", kernel.KindIdentity,
		doc(allow("Places", []string{"places:*"})),
	},
	{
		"IdentityFullAccess", "People, groups, policies, tokens and sign-in, and reading the audit log.", kernel.KindIdentity,
		// The audit log was identity's before every module recorded events;
		// whoever manages people still reads who changed what.
		doc(allow("Identity", []string{"identity:*"}), allow("ReadAuditLog", []string{"events:ListEvents", "events:ListEventTypes"})),
	},
	{
		"EventsFullAccess", "The audit log and event subscriptions.", kernel.KindIdentity,
		doc(allow("Events", []string{"events:*"})),
	},
	{
		"BrandingFullAccess", "The brand.", kernel.KindIdentity,
		doc(allow("Branding", []string{"branding:*"})),
	},
	{
		"SystemReadOnlyAccess", "Runtime diagnostics.", kernel.KindIdentity,
		doc(allow("Diagnostics", []string{"system:*"})),
	},
	{
		"PersonalTokensAccess", "A person's own tokens for tools.", kernel.KindIdentity,
		doc(allow("OwnTokens", []string{"identity:*PersonalToken*"}, "srn:spaceweave:identity::user/"+PrincipalIDVariable)),
	},
	{
		"FullAccessGuardrail", "Allows everything. Attach it alongside guardrails that deny specific actions, or replace it with a list of what's allowed.", kernel.KindGuardrail,
		doc(allow("AllowEverything", []string{"*"})),
	},
}

// ManagedNamed is the managed policy with that name.
func ManagedNamed(name string) (Managed, bool) {
	i := slices.IndexFunc(ManagedPolicies, func(m Managed) bool { return m.Name == name })
	if i < 0 {
		return Managed{}, false
	}
	return ManagedPolicies[i], true
}

// Built-in groups, as the old built-in roles: administrator, editor and
// viewer, each with managed policies attached rather than capabilities.
var builtInGroups = map[string][]string{
	"administrator": {"AdministratorAccess"},
	"editor":        {"FloorPlansFullAccess", "PersonalTokensAccess"},
	"viewer":        {"ViewOnlyAccess"},
}

// BuiltInGroupPolicies are the managed policies a built-in group has
// attached, which can't be detached; nil for any other group.
func BuiltInGroupPolicies(group string) []Managed {
	names := builtInGroups[group]
	if len(names) == 0 {
		return nil
	}
	out := make([]Managed, 0, len(names))
	for _, n := range names {
		m, _ := ManagedNamed(n)
		out = append(out, m)
	}
	return out
}
