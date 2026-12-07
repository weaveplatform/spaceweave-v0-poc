package api

import (
	"strings"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// The Identity module's events. Data names people, groups, tokens and
// providers by id; their names are looked up when the event is read. A
// deleted thing's own name is kept in its event, as nothing is left to
// look it up from; a person's name never is.

// UserEvent is about one person.
type UserEvent struct {
	User string `json:"user"`
}

// UserInvited is a person invited, into groups.
type UserInvited struct {
	User   string   `json:"user"`
	Groups []string `json:"groups"`
}

// UserCreated is an account made without an invitation: the first
// administrator at setup, or someone a provider let in.
type UserCreated struct {
	User string `json:"user"`
	// Via is "setup" or "sso".
	Via      string `json:"via"`
	Provider string `json:"provider,omitempty"`
}

// UserFields are what an administrator changes about a person.
type UserFields struct {
	Name   *string   `json:"name,omitempty"`
	Status *Status   `json:"status,omitempty"`
	Groups *[]string `json:"groups,omitempty"`
}

// UserUpdated is a person changed: the new values of what changed, and in
// Previous the old.
type UserUpdated struct {
	User string `json:"user"`
	UserFields
	Previous UserFields `json:"previous"`
}

// CodeIssued is a one-time code made for a person: a password reset, a
// fresh invitation, or a recovery code from the server's console.
type CodeIssued struct {
	User string `json:"user"`
	// Purpose is "reset" or "invite".
	Purpose string `json:"purpose"`
}

// SignedIn is a person signing in, and what single sign-on changed.
type SignedIn struct {
	User string `json:"user"`
	// Method is "password" or "sso".
	Method   string    `json:"method"`
	Provider string    `json:"provider,omitempty"`
	Groups   *[]string `json:"groups,omitempty"`
	// GroupsKept says why the groups were left as they were.
	GroupsKept string `json:"groupsKept,omitempty"`
	Previous   struct {
		Groups *[]string `json:"groups,omitempty"`
	} `json:"previous"`
}

// SSOLinked is an account linked to a provider's subject by email.
type SSOLinked struct {
	User     string `json:"user"`
	Provider string `json:"provider"`
}

// SignInRefused is a single sign-on refused, and why. Detail is for the
// administrator; the person signing in only saw the reason.
type SignInRefused struct {
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
	Detail   string `json:"detail"`
}

// GroupEvent is about a group.
type GroupEvent struct {
	Group string `json:"group"`
}

// GroupFields are a group's own fields.
type GroupFields struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// GroupUpdated is a group renamed or redescribed.
type GroupUpdated struct {
	Group string `json:"group"`
	GroupFields
	Previous GroupFields `json:"previous"`
}

// GroupDeleted keeps the group's name.
type GroupDeleted struct {
	Group string `json:"group"`
	Name  string `json:"name"`
}

// Membership is a person joining or leaving a group.
type Membership struct {
	Group string `json:"group"`
	User  string `json:"user"`
}

// PolicyEvent is about a customer-managed policy.
type PolicyEvent struct {
	Policy string            `json:"policy"`
	Kind   kernel.PolicyKind `json:"kind,omitempty"`
}

// PolicyVersionEvent is about one version of a policy.
type PolicyVersionEvent struct {
	Policy  string `json:"policy"`
	Version string `json:"version"`
	Default bool   `json:"default,omitempty"`
}

// DefaultVersionSet is the version in force changing.
type DefaultVersionSet struct {
	Policy   string `json:"policy"`
	Version  string `json:"version"`
	Previous struct {
		Version string `json:"version,omitempty"`
	} `json:"previous"`
}

// PrincipalPolicy is a policy attached to, detached from, or set as the
// boundary of a principal (user/<id>, group/<id> or token/<id>), or an
// inline policy of one, by Name.
type PrincipalPolicy struct {
	Principal string `json:"principal"`
	Policy    string `json:"policy,omitempty"`
	Name      string `json:"name,omitempty"`
}

// GuardrailEvent is a guardrail attached to or detached from the
// organisation or a site.
type GuardrailEvent struct {
	Policy string     `json:"policy"`
	Target kernel.SRN `json:"target"`
}

// TokenEvent is a token issued or revoked. Owner is the person whose
// personal token it is. A revoked token keeps its name.
type TokenEvent struct {
	Token string    `json:"token"`
	Kind  TokenKind `json:"kind"`
	Owner string    `json:"owner,omitempty"`
	Name  string    `json:"name,omitempty"`
}

// ProviderFields are what an administrator changes about a provider.
type ProviderFields struct {
	Name    *string `json:"name,omitempty"`
	Issuer  *string `json:"issuer,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// ProviderEvent is a provider added, changed or removed; a removed one
// keeps its name.
type ProviderEvent struct {
	Provider string `json:"provider"`
	ProviderFields
	Previous *ProviderFields `json:"previous,omitempty"`
}

// SettingsFields are the sign-in settings, durations in Go's notation.
type SettingsFields struct {
	AnonymousViewing *bool   `json:"anonymousViewing,omitempty"`
	LocalSignIn      *bool   `json:"localSignIn,omitempty"`
	SessionIdle      *string `json:"sessionIdle,omitempty"`
	SessionMax       *string `json:"sessionMax,omitempty"`
}

// SettingsUpdated is the sign-in settings changed.
type SettingsUpdated struct {
	SettingsFields
	Previous SettingsFields `json:"previous"`
}

// Why a request was refused.
const (
	DeniedNoAllow   = "no-allow"
	DeniedExplicit  = "explicit-deny"
	DeniedGuardrail = "guardrail"
	DeniedBoundary  = "boundary"
)

// AccessDenied is a request refused: the operation, the resource, and
// what refused it, naming the policy and statement when one did.
type AccessDenied struct {
	Action    kernel.Action  `json:"action"`
	Resource  kernel.SRN     `json:"resource"`
	Outcome   kernel.Outcome `json:"outcome"`
	Reason    string         `json:"reason"`
	Policy    string         `json:"policy,omitempty"`
	Statement string         `json:"statement,omitempty"`
}

func who(n kernel.Names, e kernel.Event) string { return n.Actor(e.Actor) }
func person(n kernel.Names, id string) string   { return n.Ref("user", id) }
func group(n kernel.Names, id string) string    { return n.Ref("group", id) }

func principalName(n kernel.Names, ref string) string {
	kind, id, _ := strings.Cut(ref, "/")
	return n.Ref(kind, id)
}

func names(n kernel.Names, kind string, ids []string) string {
	if len(ids) == 0 {
		return "no groups"
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = n.Ref(kind, id)
	}
	return strings.Join(out, ", ")
}

// Identity's event types.
var (
	EventUserInvited = kernel.DefineEvent("identity", "user", "invited", 1, "A person was invited",
		func(n kernel.Names, e kernel.Event, d UserInvited) string {
			s := who(n, e) + " invited " + person(n, d.User)
			if len(d.Groups) > 0 {
				s += " into " + names(n, "group", d.Groups)
			}
			return s
		})
	EventUserCreated = kernel.DefineEvent("identity", "user", "created", 1,
		"An account was made at setup or by single sign-on",
		func(n kernel.Names, e kernel.Event, d UserCreated) string {
			if d.Via == "setup" {
				return person(n, d.User) + " set up Spaceweave as its first administrator"
			}
			return person(n, d.User) + "'s account was made when they first signed in through " + n.Ref("identity-provider", d.Provider)
		})
	EventUserUpdated = kernel.DefineEvent("identity", "user", "updated", 1, "A person's name, status or groups changed",
		func(n kernel.Names, e kernel.Event, d UserUpdated) string {
			var parts []string
			if d.Name != nil {
				parts = append(parts, "renamed them")
			}
			if d.Status != nil {
				parts = append(parts, "made them "+string(*d.Status))
			}
			if d.Groups != nil {
				parts = append(parts, "put them in "+names(n, "group", *d.Groups))
			}
			if len(parts) == 0 {
				parts = append(parts, "changed nothing")
			}
			return who(n, e) + " changed " + person(n, d.User) + ": " + strings.Join(parts, ", ")
		})
	EventCodeIssued = kernel.DefineEvent("identity", "user", "code_issued", 1,
		"A password reset link or a new invitation was made for a person",
		func(n kernel.Names, e kernel.Event, d CodeIssued) string {
			if d.Purpose == "invite" {
				return who(n, e) + " made a new invitation for " + person(n, d.User)
			}
			return who(n, e) + " made a password reset link for " + person(n, d.User)
		})
	EventUserRecovered = kernel.DefineEvent("identity", "user", "recovered", 1,
		"A recovery code was made for an administrator from the server's console",
		func(n kernel.Names, _ kernel.Event, d UserEvent) string {
			return "A recovery code was made for " + person(n, d.User) + " from the server's console"
		})
	EventPasswordSet = kernel.DefineEvent("identity", "user", "password_set", 1,
		"A person accepted an invitation or reset their password",
		func(n kernel.Names, _ kernel.Event, d CodeIssued) string {
			if d.Purpose == "invite" {
				return person(n, d.User) + " accepted their invitation"
			}
			return person(n, d.User) + " reset their password"
		})
	EventSignedIn = kernel.DefineEvent("identity", "user", "signed_in", 1, "A person signed in",
		func(n kernel.Names, _ kernel.Event, d SignedIn) string {
			s := person(n, d.User) + " signed in"
			if d.Method == "sso" {
				s += " through " + n.Ref("identity-provider", d.Provider)
			} else {
				s += " with a password"
			}
			if d.Groups != nil {
				s += "; their groups are now " + names(n, "group", *d.Groups)
			}
			if d.GroupsKept != "" {
				s += "; their groups were left as they were: " + d.GroupsKept
			}
			return s
		})
	EventSSOLinked = kernel.DefineEvent("identity", "user", "sso_linked", 1,
		"A person's account was linked to their single sign-on by email",
		func(n kernel.Names, _ kernel.Event, d SSOLinked) string {
			return person(n, d.User) + "'s account was linked to their sign-in through " + n.Ref("identity-provider", d.Provider)
		})
	EventSignInRefused = kernel.DefineEvent("identity", "sign_in", "refused", 1, "A single sign-on was refused",
		func(n kernel.Names, _ kernel.Event, d SignInRefused) string {
			return "A sign-in through " + n.Ref("identity-provider", d.Provider) + " was refused (" + d.Reason + "): " + d.Detail
		}).Refusal()

	EventGroupCreated = kernel.DefineEvent("identity", "group", "created", 1, "A group was created",
		func(n kernel.Names, e kernel.Event, d GroupEvent) string {
			return who(n, e) + " created the group " + group(n, d.Group)
		})
	EventGroupUpdated = kernel.DefineEvent("identity", "group", "updated", 1, "A group was renamed or redescribed",
		func(n kernel.Names, e kernel.Event, d GroupUpdated) string {
			if d.Previous.Name != nil {
				return who(n, e) + " renamed the group " + *d.Previous.Name + " to " + group(n, d.Group)
			}
			return who(n, e) + " changed the description of " + group(n, d.Group)
		})
	EventGroupDeleted = kernel.DefineEvent("identity", "group", "deleted", 1, "A group was deleted",
		func(n kernel.Names, e kernel.Event, d GroupDeleted) string {
			return who(n, e) + " deleted the group " + d.Name
		})
	EventMemberAdded = kernel.DefineEvent("identity", "group", "member_added", 1, "A person was added to a group",
		func(n kernel.Names, e kernel.Event, d Membership) string {
			return who(n, e) + " added " + person(n, d.User) + " to " + group(n, d.Group)
		})
	EventMemberRemoved = kernel.DefineEvent("identity", "group", "member_removed", 1, "A person was removed from a group",
		func(n kernel.Names, e kernel.Event, d Membership) string {
			return who(n, e) + " removed " + person(n, d.User) + " from " + group(n, d.Group)
		})

	EventPolicyCreated = kernel.DefineEvent("identity", "policy", "created", 1, "A policy was created",
		func(n kernel.Names, e kernel.Event, d PolicyEvent) string {
			return who(n, e) + " created the " + string(d.Kind) + " policy " + d.Policy
		})
	EventPolicyDeleted = kernel.DefineEvent("identity", "policy", "deleted", 1, "A policy was deleted",
		func(n kernel.Names, e kernel.Event, d PolicyEvent) string {
			return who(n, e) + " deleted the policy " + d.Policy
		})
	EventPolicyVersionCreated = kernel.DefineEvent("identity", "policy", "version_created", 1,
		"A new version of a policy was saved",
		func(n kernel.Names, e kernel.Event, d PolicyVersionEvent) string {
			s := who(n, e) + " saved version " + d.Version + " of " + d.Policy
			if d.Default {
				s += " and put it in force"
			}
			return s
		})
	EventPolicyVersionDeleted = kernel.DefineEvent("identity", "policy", "version_deleted", 1,
		"A version of a policy was deleted",
		func(n kernel.Names, e kernel.Event, d PolicyVersionEvent) string {
			return who(n, e) + " deleted version " + d.Version + " of " + d.Policy
		})
	EventDefaultVersionSet = kernel.DefineEvent("identity", "policy", "default_version_set", 1,
		"A different version of a policy was put in force",
		func(n kernel.Names, e kernel.Event, d DefaultVersionSet) string {
			return who(n, e) + " put version " + d.Version + " of " + d.Policy + " in force"
		})
	EventPolicyAttached = kernel.DefineEvent("identity", "principal", "policy_attached", 1,
		"A policy was attached to a person, group or application token",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " attached " + d.Policy + " to " + principalName(n, d.Principal)
		})
	EventPolicyDetached = kernel.DefineEvent("identity", "principal", "policy_detached", 1,
		"A policy was detached from a person, group or application token",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " detached " + d.Policy + " from " + principalName(n, d.Principal)
		})
	EventInlinePolicySaved = kernel.DefineEvent("identity", "principal", "inline_policy_saved", 1,
		"An inline policy was added or replaced",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " saved the inline policy " + d.Name + " of " + principalName(n, d.Principal)
		})
	EventInlinePolicyDeleted = kernel.DefineEvent("identity", "principal", "inline_policy_deleted", 1,
		"An inline policy was deleted",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " deleted the inline policy " + d.Name + " of " + principalName(n, d.Principal)
		})
	EventBoundarySet = kernel.DefineEvent("identity", "principal", "boundary_set", 1, "A permissions boundary was set",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " limited " + principalName(n, d.Principal) + " to " + d.Policy
		})
	EventBoundaryRemoved = kernel.DefineEvent("identity", "principal", "boundary_removed", 1,
		"A permissions boundary was removed",
		func(n kernel.Names, e kernel.Event, d PrincipalPolicy) string {
			return who(n, e) + " removed the permissions boundary of " + principalName(n, d.Principal)
		})
	EventGuardrailAttached = kernel.DefineEvent("identity", "guardrail", "attached", 1,
		"A guardrail was attached to the organisation or a site",
		func(n kernel.Names, e kernel.Event, d GuardrailEvent) string {
			return who(n, e) + " attached the guardrail " + d.Policy + " to " + n.SRN(d.Target)
		})
	EventGuardrailDetached = kernel.DefineEvent("identity", "guardrail", "detached", 1, "A guardrail was detached",
		func(n kernel.Names, e kernel.Event, d GuardrailEvent) string {
			return who(n, e) + " detached the guardrail " + d.Policy + " from " + n.SRN(d.Target)
		})

	EventTokenCreated = kernel.DefineEvent("identity", "token", "created", 1, "A personal or application token was issued",
		func(n kernel.Names, e kernel.Event, d TokenEvent) string {
			return who(n, e) + " issued the " + string(d.Kind) + " token " + n.Ref("token", d.Token)
		})
	EventTokenRevoked = kernel.DefineEvent("identity", "token", "revoked", 1, "A personal or application token was revoked",
		func(n kernel.Names, e kernel.Event, d TokenEvent) string {
			name := d.Name
			if name == "" {
				name = n.Ref("token", d.Token)
			}
			return who(n, e) + " revoked the " + string(d.Kind) + " token " + name
		})

	EventProviderCreated = kernel.DefineEvent("identity", "identity_provider", "created", 1,
		"A single sign-on provider was added",
		func(n kernel.Names, e kernel.Event, d ProviderEvent) string {
			return who(n, e) + " added the single sign-on provider " + n.Ref("identity-provider", d.Provider)
		})
	EventProviderUpdated = kernel.DefineEvent("identity", "identity_provider", "updated", 1,
		"A single sign-on provider was changed, turned on or turned off",
		func(n kernel.Names, e kernel.Event, d ProviderEvent) string {
			s := who(n, e) + " changed the single sign-on provider " + n.Ref("identity-provider", d.Provider)
			if d.Enabled != nil && *d.Enabled {
				s = who(n, e) + " turned on single sign-on through " + n.Ref("identity-provider", d.Provider)
			} else if d.Enabled != nil {
				s = who(n, e) + " turned off single sign-on through " + n.Ref("identity-provider", d.Provider)
			}
			return s
		})
	EventProviderDeleted = kernel.DefineEvent("identity", "identity_provider", "deleted", 1,
		"A single sign-on provider was removed",
		func(n kernel.Names, e kernel.Event, d ProviderEvent) string {
			name := d.Provider
			if d.Name != nil {
				name = *d.Name
			}
			return who(n, e) + " removed the single sign-on provider " + name
		})
	EventSettingsUpdated = kernel.DefineEvent("identity", "settings", "updated", 1, "The sign-in settings changed",
		func(n kernel.Names, e kernel.Event, d SettingsUpdated) string {
			var parts []string
			if d.AnonymousViewing != nil {
				parts = append(parts, onOff("viewing without signing in", *d.AnonymousViewing))
			}
			if d.LocalSignIn != nil {
				parts = append(parts, onOff("password sign-in", *d.LocalSignIn))
			}
			if d.SessionIdle != nil || d.SessionMax != nil {
				parts = append(parts, "changed how long sessions last")
			}
			if len(parts) == 0 {
				return who(n, e) + " saved the sign-in settings unchanged"
			}
			return who(n, e) + " " + strings.Join(parts, ", ")
		})

	EventAccessDenied = kernel.DefineEvent("identity", "access", "denied", 1, "A request was refused",
		func(n kernel.Names, e kernel.Event, d AccessDenied) string {
			s := who(n, e) + " was refused " + string(d.Action) + " on " + n.SRN(d.Resource)
			switch d.Reason {
			case DeniedExplicit:
				s += ": " + d.Policy + " denies it"
			case DeniedGuardrail:
				s += ": the guardrail " + d.Policy + " doesn't allow it"
			case DeniedBoundary:
				s += ": their permissions boundary " + d.Policy + " doesn't allow it"
			default:
				s += ": no policy of theirs allows it"
			}
			return s
		}).Refusal()
)

func onOff(what string, on bool) string {
	if on {
		return "turned on " + what
	}
	return "turned off " + what
}

// EventTypes are Identity's entries in the event catalogue.
func EventTypes() []kernel.EventType {
	return []kernel.EventType{
		EventUserInvited.EventType, EventUserCreated.EventType, EventUserUpdated.EventType, EventCodeIssued.EventType,
		EventUserRecovered.EventType, EventPasswordSet.EventType, EventSignedIn.EventType, EventSSOLinked.EventType,
		EventSignInRefused.EventType,
		EventGroupCreated.EventType, EventGroupUpdated.EventType, EventGroupDeleted.EventType,
		EventMemberAdded.EventType, EventMemberRemoved.EventType,
		EventPolicyCreated.EventType, EventPolicyDeleted.EventType, EventPolicyVersionCreated.EventType,
		EventPolicyVersionDeleted.EventType, EventDefaultVersionSet.EventType,
		EventPolicyAttached.EventType, EventPolicyDetached.EventType, EventInlinePolicySaved.EventType,
		EventInlinePolicyDeleted.EventType, EventBoundarySet.EventType, EventBoundaryRemoved.EventType,
		EventGuardrailAttached.EventType, EventGuardrailDetached.EventType,
		EventTokenCreated.EventType, EventTokenRevoked.EventType,
		EventProviderCreated.EventType, EventProviderUpdated.EventType, EventProviderDeleted.EventType,
		EventSettingsUpdated.EventType, EventAccessDenied.EventType,
	}
}

// DeniedBecause is why d refused a request, and the policy and statement
// that did when one did: an explicit deny first, then a guardrail or
// boundary that didn't allow it.
func DeniedBecause(d kernel.Decision) (reason, policy, statement string) {
	for _, r := range d.Reasons {
		if r.Effect == kernel.Deny && !r.Ceiling && r.Kind == kernel.KindIdentity {
			return DeniedExplicit, r.Policy, r.Sid
		}
	}
	for _, r := range d.Reasons {
		if r.Effect != kernel.Deny {
			continue
		}
		switch r.Kind {
		case kernel.KindGuardrail:
			return DeniedGuardrail, r.Policy, r.Sid
		case kernel.KindBoundary:
			return DeniedBoundary, r.Policy, r.Sid
		case kernel.KindIdentity:
		}
	}
	return DeniedNoAllow, "", ""
}
