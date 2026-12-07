package kernel

import (
	"path"
	"slices"
	"strings"
)

// Action is one business operation, named service:Operation as in AWS's
// Service Authorization Reference, such as floorplans:ApproveFloorPlan.
// Every request that needs permission names exactly one.
type Action string

// Service is the part before the colon.
func (a Action) Service() string { s, _, _ := strings.Cut(string(a), ":"); return s }

// AccessLevel classifies an action as the AWS reference does.
type AccessLevel string

// Access levels.
const (
	LevelList        AccessLevel = "List"
	LevelRead        AccessLevel = "Read"
	LevelWrite       AccessLevel = "Write"
	LevelPermissions AccessLevel = "Permissions management"
)

// ResourceType names a kind of resource an action applies to; its SRN
// format is in ResourceTypes.
type ResourceType string

// Resource types.
const (
	ResOrganisation ResourceType = "organisation"
	ResSite         ResourceType = "site"
	ResBuilding     ResourceType = "building"
	ResFloor        ResourceType = "floor"
	ResPlan         ResourceType = "plan"
	ResUser         ResourceType = "user"
	ResGroup        ResourceType = "group"
	ResPolicy       ResourceType = "policy"
	ResToken        ResourceType = "token"
	ResProvider     ResourceType = "identity-provider"
	ResSettings     ResourceType = "settings"
	ResBrand        ResourceType = "brand"
	ResRuntime      ResourceType = "runtime"
	ResEventLog     ResourceType = "event-log"
	ResSubscription ResourceType = "event-subscription"
)

// ResourceTypeDef is a resource type and the SRN its resources have.
type ResourceTypeDef struct {
	Type    ResourceType `json:"type"`
	Service string       `json:"service"`
	Format  string       `json:"srnFormat"`
}

// ResourceTypes are every resource type, with their SRN formats.
var ResourceTypes = []ResourceTypeDef{
	{ResOrganisation, "places", "srn:spaceweave:places::organisation"},
	{ResSite, "places", "srn:spaceweave:places::site/${SiteId}"},
	{ResBuilding, "places", "srn:spaceweave:places::site/${SiteId}/building/${BuildingId}"},
	{ResFloor, "places", "srn:spaceweave:places::site/${SiteId}/building/${BuildingId}/floor/${FloorId}"},
	{ResPlan, "floorplans", "srn:spaceweave:floorplans::site/${SiteId}/building/${BuildingId}/floor/${FloorId}/plan/${PlanId}" +
		" (srn:spaceweave:floorplans::plan/${PlanId} while on no floor)"},
	{ResUser, "identity", "srn:spaceweave:identity::user/${UserId}"},
	{ResGroup, "identity", "srn:spaceweave:identity::group/${GroupId}"},
	{ResPolicy, "identity", "srn:spaceweave:identity::policy/${PolicyId} (srn:spaceweave:identity:spaceweave:policy/${Name} when Spaceweave manages it)"},
	{ResToken, "identity", "srn:spaceweave:identity::token/${TokenId}"},
	{ResProvider, "identity", "srn:spaceweave:identity::identity-provider/${ProviderId}"},
	{ResSettings, "identity", "srn:spaceweave:identity::settings"},
	{ResBrand, "branding", "srn:spaceweave:branding::brand"},
	{ResRuntime, "system", "srn:spaceweave:system::runtime"},
	{ResEventLog, "events", "srn:spaceweave:events::event-log"},
	{ResSubscription, "events", "srn:spaceweave:events::event-subscription/${SubscriptionId}"},
}

// ActionDef is one entry of the catalogue.
type ActionDef struct {
	Action      Action         `json:"action"`
	Level       AccessLevel    `json:"accessLevel"`
	Resources   []ResourceType `json:"resourceTypes"`
	Description string         `json:"description"`
}

func def(a Action, l AccessLevel, d string, r ...ResourceType) ActionDef {
	return ActionDef{Action: a, Level: l, Resources: r, Description: d}
}

// Actions this code checks by name.
const (
	ListFloorPlans   Action = "floorplans:ListFloorPlans"
	GetFloorPlan     Action = "floorplans:GetFloorPlan"
	UploadFloorPlan  Action = "floorplans:UploadFloorPlan"
	UpdateFloorPlan  Action = "floorplans:UpdateFloorPlan"
	RetraceFloorPlan Action = "floorplans:RetraceFloorPlan"
	DeleteFloorPlan  Action = "floorplans:DeleteFloorPlan"
	ApproveFloorPlan Action = "floorplans:ApproveFloorPlan"
	RejectFloorPlan  Action = "floorplans:RejectFloorPlan"
	ExportFloorPlans Action = "floorplans:ExportFloorPlans"

	GetOrganisation    Action = "places:GetOrganisation"
	UpdateOrganisation Action = "places:UpdateOrganisation"
	ListSites          Action = "places:ListSites"
	GetSite            Action = "places:GetSite"
	CreateSite         Action = "places:CreateSite"
	UpdateSite         Action = "places:UpdateSite"
	DeleteSite         Action = "places:DeleteSite"
	ListBuildings      Action = "places:ListBuildings"
	GetBuilding        Action = "places:GetBuilding"
	CreateBuilding     Action = "places:CreateBuilding"
	UpdateBuilding     Action = "places:UpdateBuilding"
	DeleteBuilding     Action = "places:DeleteBuilding"
	ListFloors         Action = "places:ListFloors"
	GetFloor           Action = "places:GetFloor"
	CreateFloor        Action = "places:CreateFloor"
	UpdateFloor        Action = "places:UpdateFloor"
	DeleteFloor        Action = "places:DeleteFloor"
	AssignFloorPlan    Action = "places:AssignFloorPlan"
	UnassignFloorPlan  Action = "places:UnassignFloorPlan"

	ListUsers             Action = "identity:ListUsers"
	GetUser               Action = "identity:GetUser"
	CreateUser            Action = "identity:CreateUser"
	UpdateUser            Action = "identity:UpdateUser"
	ResetUserPassword     Action = "identity:ResetUserPassword"
	ListGroups            Action = "identity:ListGroups"
	GetGroup              Action = "identity:GetGroup"
	CreateGroup           Action = "identity:CreateGroup"
	UpdateGroup           Action = "identity:UpdateGroup"
	DeleteGroup           Action = "identity:DeleteGroup"
	AddUserToGroup        Action = "identity:AddUserToGroup"
	RemoveUserFromGroup   Action = "identity:RemoveUserFromGroup"
	ListPolicies          Action = "identity:ListPolicies"
	GetPolicy             Action = "identity:GetPolicy"
	GetPolicyVersion      Action = "identity:GetPolicyVersion"
	CreatePolicy          Action = "identity:CreatePolicy"
	DeletePolicy          Action = "identity:DeletePolicy"
	CreatePolicyVersion   Action = "identity:CreatePolicyVersion"
	DeletePolicyVersion   Action = "identity:DeletePolicyVersion"
	SetDefaultPolicyVer   Action = "identity:SetDefaultPolicyVersion"
	ListEntitiesForPolicy Action = "identity:ListEntitiesForPolicy"
	ValidatePolicy        Action = "identity:ValidatePolicy"
	GetPrincipalPolicies  Action = "identity:ListPrincipalPolicies"
	AttachPolicy          Action = "identity:AttachPrincipalPolicy"
	DetachPolicy          Action = "identity:DetachPrincipalPolicy"
	PutInlinePolicy       Action = "identity:PutPrincipalPolicy"
	DeleteInlinePolicy    Action = "identity:DeletePrincipalPolicy"
	PutBoundary           Action = "identity:PutPermissionsBoundary"
	DeleteBoundary        Action = "identity:DeletePermissionsBoundary"
	ListGuardrails        Action = "identity:ListGuardrails"
	AttachGuardrail       Action = "identity:AttachGuardrail"
	DetachGuardrail       Action = "identity:DetachGuardrail"
	SimulatePolicy        Action = "identity:SimulatePrincipalPolicy"
	GetLastAccessed       Action = "identity:GetServiceLastAccessedDetails"
	ListAppTokens         Action = "identity:ListApplicationTokens"
	CreateAppToken        Action = "identity:CreateApplicationToken"
	RevokeAppToken        Action = "identity:RevokeApplicationToken"
	ListPersonalTokens    Action = "identity:ListPersonalTokens"
	CreatePersonalToken   Action = "identity:CreatePersonalToken"
	RevokePersonalToken   Action = "identity:RevokePersonalToken"
	GetAccessSettings     Action = "identity:GetAccessSettings"
	UpdateAccessSettings  Action = "identity:UpdateAccessSettings"
	ListProviders         Action = "identity:ListIdentityProviders"
	GetProvider           Action = "identity:GetIdentityProvider"
	CreateProvider        Action = "identity:CreateIdentityProvider"
	UpdateProvider        Action = "identity:UpdateIdentityProvider"
	DeleteProvider        Action = "identity:DeleteIdentityProvider"
	CheckProvider         Action = "identity:CheckIdentityProvider"

	UpdateBranding        Action = "branding:UpdateBranding"
	GetRuntimeDiagnostics Action = "system:GetRuntimeDiagnostics"

	ListEvents               Action = "events:ListEvents"
	ListEventTypes           Action = "events:ListEventTypes"
	ListSubscriptions        Action = "events:ListSubscriptions"
	GetSubscription          Action = "events:GetSubscription"
	CreateSubscription       Action = "events:CreateSubscription"
	UpdateSubscription       Action = "events:UpdateSubscription"
	DeleteSubscription       Action = "events:DeleteSubscription"
	RotateSubscriptionSecret Action = "events:RotateSubscriptionSecret"
	TestSubscription         Action = "events:TestSubscription"
	ListDeliveries           Action = "events:ListDeliveries"
	RedeliverEvent           Action = "events:RedeliverEvent"
)

// Catalogue is every action. It is the one source of truth: the action
// reference, the Cedar schema and wildcard expansion all read it.
var Catalogue = []ActionDef{
	def(ListFloorPlans, LevelList, "List the floor plans one may see", ResPlan),
	def(GetFloorPlan, LevelRead, "Open a floor plan, its model, files and processing state", ResPlan),
	def(UploadFloorPlan, LevelWrite, "Upload a new floor plan; it is on no floor yet", ResPlan),
	def(UpdateFloorPlan, LevelWrite, "Change a floor plan's layout, title or reading profile", ResPlan),
	def(RetraceFloorPlan, LevelWrite, "Trace a floor plan again", ResPlan),
	def(DeleteFloorPlan, LevelWrite, "Delete a floor plan", ResPlan),
	def(ApproveFloorPlan, LevelWrite, "Approve a draft so people see it", ResPlan),
	def(RejectFloorPlan, LevelWrite, "Send a floor plan back for another pass", ResPlan),
	def(ExportFloorPlans, LevelRead, "Download the generated floor plan catalogue as a whole", ResPlan),

	def(GetOrganisation, LevelRead, "See the organisation", ResOrganisation),
	def(UpdateOrganisation, LevelWrite, "Rename the organisation or change its region", ResOrganisation),
	def(ListSites, LevelList, "List sites", ResSite),
	def(GetSite, LevelRead, "See a site", ResSite),
	def(CreateSite, LevelWrite, "Create a site; authorized on the organisation", ResOrganisation),
	def(UpdateSite, LevelWrite, "Change a site", ResSite),
	def(DeleteSite, LevelWrite, "Delete an empty site", ResSite),
	def(ListBuildings, LevelList, "List buildings", ResBuilding),
	def(GetBuilding, LevelRead, "See a building", ResBuilding),
	def(CreateBuilding, LevelWrite, "Create a building; authorized on its site", ResSite),
	def(UpdateBuilding, LevelWrite, "Change a building", ResBuilding),
	def(DeleteBuilding, LevelWrite, "Delete an empty building", ResBuilding),
	def(ListFloors, LevelList, "List floors", ResFloor),
	def(GetFloor, LevelRead, "See a floor", ResFloor),
	def(CreateFloor, LevelWrite, "Create a floor; authorized on its building", ResBuilding),
	def(UpdateFloor, LevelWrite, "Change a floor", ResFloor),
	def(DeleteFloor, LevelWrite, "Delete an empty floor", ResFloor),
	def(AssignFloorPlan, LevelWrite, "Put a floor plan on a floor, or make it current", ResFloor),
	def(UnassignFloorPlan, LevelWrite, "Take a floor plan off a floor", ResFloor),

	def(ListUsers, LevelList, "List people", ResUser),
	def(GetUser, LevelRead, "See a person", ResUser),
	def(CreateUser, LevelWrite, "Invite a person", ResUser),
	def(UpdateUser, LevelWrite, "Rename, enable or disable a person", ResUser),
	def(ResetUserPassword, LevelWrite, "Make a code a person resets their password with", ResUser),
	def(ListGroups, LevelList, "List groups", ResGroup),
	def(GetGroup, LevelRead, "See a group", ResGroup),
	def(CreateGroup, LevelWrite, "Create a group", ResGroup),
	def(UpdateGroup, LevelWrite, "Rename a group", ResGroup),
	def(DeleteGroup, LevelWrite, "Delete a group", ResGroup),
	def(AddUserToGroup, LevelPermissions, "Add a person to a group", ResGroup),
	def(RemoveUserFromGroup, LevelPermissions, "Remove a person from a group", ResGroup),
	def(ListPolicies, LevelList, "List policies", ResPolicy),
	def(GetPolicy, LevelRead, "See a policy", ResPolicy),
	def(GetPolicyVersion, LevelRead, "See a version of a policy", ResPolicy),
	def(CreatePolicy, LevelPermissions, "Create a customer-managed policy", ResPolicy),
	def(DeletePolicy, LevelPermissions, "Delete a customer-managed policy", ResPolicy),
	def(CreatePolicyVersion, LevelPermissions, "Add a version to a policy", ResPolicy),
	def(DeletePolicyVersion, LevelPermissions, "Delete a version of a policy", ResPolicy),
	def(SetDefaultPolicyVer, LevelPermissions, "Choose the version of a policy that is in force", ResPolicy),
	def(ListEntitiesForPolicy, LevelList, "List what a policy is attached to", ResPolicy),
	def(ValidatePolicy, LevelRead, "Check a policy document", ResPolicy),
	def(GetPrincipalPolicies, LevelList, "List a principal's attached and inline policies and boundary", ResUser, ResGroup, ResToken),
	def(AttachPolicy, LevelPermissions, "Attach a managed policy to a person, group or application token", ResUser, ResGroup, ResToken),
	def(DetachPolicy, LevelPermissions, "Detach a managed policy", ResUser, ResGroup, ResToken),
	def(PutInlinePolicy, LevelPermissions, "Add or replace an inline policy", ResUser, ResGroup, ResToken),
	def(DeleteInlinePolicy, LevelPermissions, "Delete an inline policy", ResUser, ResGroup, ResToken),
	def(PutBoundary, LevelPermissions, "Set a permissions boundary", ResUser, ResToken),
	def(DeleteBoundary, LevelPermissions, "Remove a permissions boundary", ResUser, ResToken),
	def(ListGuardrails, LevelList, "List guardrail policies and where they are attached", ResOrganisation, ResSite),
	def(AttachGuardrail, LevelPermissions, "Attach a guardrail to the organisation or a site", ResOrganisation, ResSite),
	def(DetachGuardrail, LevelPermissions, "Detach a guardrail", ResOrganisation, ResSite),
	def(SimulatePolicy, LevelRead, "Simulate a principal's access", ResUser, ResGroup, ResToken),
	def(GetLastAccessed, LevelRead, "See when a principal last used each service and action", ResUser, ResToken),
	def(ListAppTokens, LevelList, "List application tokens", ResToken),
	def(CreateAppToken, LevelWrite, "Create an application token", ResToken),
	def(RevokeAppToken, LevelWrite, "Revoke an application token", ResToken),
	def(ListPersonalTokens, LevelList, "List a person's own tokens", ResUser),
	def(CreatePersonalToken, LevelWrite, "Create a personal token", ResUser),
	def(RevokePersonalToken, LevelWrite, "Revoke a personal token", ResUser),
	def(GetAccessSettings, LevelRead, "See the sign-in settings", ResSettings),
	def(UpdateAccessSettings, LevelWrite, "Change the sign-in settings", ResSettings),
	def(ListProviders, LevelList, "List single sign-on providers", ResProvider),
	def(GetProvider, LevelRead, "See a single sign-on provider", ResProvider),
	def(CreateProvider, LevelWrite, "Add a single sign-on provider", ResProvider),
	def(UpdateProvider, LevelWrite, "Change a single sign-on provider", ResProvider),
	def(DeleteProvider, LevelWrite, "Remove a single sign-on provider", ResProvider),
	def(CheckProvider, LevelRead, "Test a single sign-on provider's settings", ResProvider),

	def(UpdateBranding, LevelWrite, "Change the brand: names, logos and themes", ResBrand),
	def(GetRuntimeDiagnostics, LevelRead, "See runtime configuration and plan counts", ResRuntime),

	def(ListEvents, LevelRead, "Read the audit log: every change and refused request", ResEventLog),
	def(ListEventTypes, LevelList, "List the kinds of event recorded", ResEventLog),
	def(ListSubscriptions, LevelList, "List event subscriptions", ResSubscription),
	def(GetSubscription, LevelRead, "See an event subscription", ResSubscription),
	def(CreateSubscription, LevelWrite, "Send events to a URL", ResSubscription),
	def(UpdateSubscription, LevelWrite, "Change an event subscription, or turn it on or off", ResSubscription),
	def(DeleteSubscription, LevelWrite, "Delete an event subscription", ResSubscription),
	def(RotateSubscriptionSecret, LevelWrite, "Replace an event subscription's signing secret", ResSubscription),
	def(TestSubscription, LevelWrite, "Send a test event to an event subscription", ResSubscription),
	def(ListDeliveries, LevelRead, "See an event subscription's deliveries and their attempts", ResSubscription),
	def(RedeliverEvent, LevelWrite, "Send a delivery again", ResSubscription),
}

// Services are the services the catalogue names, in catalogue order.
func Services() []string {
	var out []string
	for _, d := range Catalogue {
		if s := d.Action.Service(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Known reports whether a is in the catalogue.
func Known(a Action) bool {
	return slices.ContainsFunc(Catalogue, func(d ActionDef) bool { return d.Action == a })
}

// MatchAction reports whether pattern (an action with * and ? wildcards,
// or "*") names a. Like IAM, action names match without regard to case.
func MatchAction(pattern string, a Action) bool {
	ok, _ := path.Match(strings.ToLower(pattern), strings.ToLower(string(a)))
	return ok
}

// ExpandActions is every catalogue action any pattern names, in catalogue
// order: wildcards resolved once, when a policy is compiled.
func ExpandActions(patterns []string) []Action {
	var out []Action
	for _, d := range Catalogue {
		if slices.ContainsFunc(patterns, func(p string) bool { return MatchAction(p, d.Action) }) {
			out = append(out, d.Action)
		}
	}
	return out
}
