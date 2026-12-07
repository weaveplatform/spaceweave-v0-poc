package api

import (
	"context"
	"time"
)

// Every grant in spaceweave is a relationship: object#relation@subject,
// read as "subject is relation of object". An object is "type:id"
// (site:london-1a2b3c); a subject is a person or application
// ("user:usr_…", "application:tok_…") or everyone holding a relation of
// another object ("group:facilities#member"). A schema in code says which
// relations each type has, which capabilities each relation grants, and that
// capabilities held on a place flow down to the places and plans beneath it
// through their parent relationships.

// Object types.
const (
	TypeOrganisation = "organisation"
	TypeSite         = "site"
	TypeBuilding     = "building"
	TypeFloor        = "floor"
	TypePlan         = "plan"
	TypeGroup        = "group"
	TypeUser         = "user"
	TypeApplication  = "application"
	// TypeAnonymous is the subject anonymous:*, someone not signed in.
	TypeAnonymous = "anonymous"
)

// Relations the schema defines beside the roles.
const (
	// RelParent links a place or plan to the place it sits in. spaceweave
	// writes these from the places themselves; nobody grants them.
	RelParent = "parent"
	// RelMember is who is in a group.
	RelMember = "member"
	// RelOwner is the person who uploaded a plan. It is a relationship,
	// not a role: it lets them see the plan always and edit it while it is
	// a draft, wherever it is.
	RelOwner = "owner"
)

// OrganisationObject is the one organisation every place sits beneath. Its
// id must match the Workplace module's organisation id.
const OrganisationObject = TypeOrganisation + ":default"

// Anyone is the subject that stands for someone not signed in; anonymous
// viewing is the relationship organisation#plans.view@anonymous:*.
const Anyone = TypeAnonymous + ":*"

// Tuple is one relationship.
type Tuple struct {
	Object   string `json:"object"`
	Relation string `json:"relation"`
	Subject  string `json:"subject"`
	// ValidUntil ends the relationship; nil lasts until it is removed.
	ValidUntil *time.Time `json:"validUntil,omitempty"`
	// Origin is who maintains it: direct (an administrator), idp (single
	// sign-on's group mapping, worked out again at each sign-in), system
	// (spaceweave, from the places and uploads) or settings.
	Origin    string    `json:"origin,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

// Tuple origins.
const (
	OriginDirect   = "direct"
	OriginIdP      = "idp"
	OriginSystem   = "system"
	OriginSettings = "settings"
)

// TupleQuery filters relationships; empty fields match everything.
type TupleQuery struct {
	Object   string
	Relation string
	Subject  string
}

// Decision is whether a subject may do something to an object, and why:
// the relationships that connect them, in order from the subject.
type Decision struct {
	Allowed bool     `json:"allowed"`
	Path    []string `json:"path"`
	// Policy is the Cedar policy that permitted it, or the one that forbade
	// it.
	Policy string `json:"policy,omitempty"`
}

// Attrs are facts about the object that policies read: a plan's status.
type Attrs map[string]string

// Reach is an object a subject may do something to, or a subject that may
// do something to an object, with why.
type Reach struct {
	Object  string   `json:"object,omitempty"`
	Subject string   `json:"subject,omitempty"`
	Path    []string `json:"path"`
}

// RelationDef is a relation an object can have.
type RelationDef struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	BuiltIn     bool         `json:"builtIn"`
	Grants      []Capability `json:"grants"`
	// On are the object types it can be held on.
	On []string `json:"on"`
	// Subjects are the kinds of subject that can hold it.
	Subjects []string `json:"subjects"`
}

// TypeDef is an object type: what it sits in and what can be done to it.
type TypeDef struct {
	Name        string       `json:"name"`
	Parents     []string     `json:"parents"`
	Permissions []Capability `json:"permissions"`
}

// Schema is the type system relationships are read through. Custom
// relations come from custom roles.
type Schema struct {
	Version   int           `json:"version"`
	Types     []TypeDef     `json:"types"`
	Relations []RelationDef `json:"relations"`
	// Cedar is the policy text the schema compiles to.
	Cedar string `json:"cedar"`
}

// Checker answers for one principal against one consistent read of the
// relationships, so a page of plans is checked against the same state.
type Checker interface {
	Check(c Capability, object string, attrs Attrs) Decision
}

// Authorizer is what other modules ask before acting on a record.
type Authorizer interface {
	// For is a checker for the context's principal.
	For(ctx context.Context) (Checker, error)
	// Own records that the context's principal owns object (a plan they
	// uploaded).
	Own(ctx context.Context, object string) error
	// Disown removes every relationship of object, when it is deleted.
	Disown(ctx context.Context, object string) error
	// SyncParents makes the system's parent relationships exactly parents:
	// the places as they now are.
	SyncParents(ctx context.Context, parents []Tuple) error
	// MyAccess is what the context's principal may do to each object it
	// can reach, for the pages to show and hide controls.
	MyAccess(ctx context.Context) (map[string][]Capability, error)
	// Owners is each owned object's owner's name, so pages can say whose a
	// draft is.
	Owners(ctx context.Context) (map[string]string, error)
}

// AccessAdmin is how an administrator reads and changes relationships.
type AccessAdmin interface {
	Schema(ctx context.Context) (Schema, error)
	Relationships(ctx context.Context, q TupleQuery) ([]Tuple, error)
	Grant(ctx context.Context, t Tuple) (Tuple, error)
	Revoke(ctx context.Context, t Tuple) error
	// Explain is whether subject may do c to object, and why.
	Explain(ctx context.Context, subject string, c Capability, object string) (Decision, error)
	// WhatCan is every object subject may do c to.
	WhatCan(ctx context.Context, subject string, c Capability) ([]Reach, error)
	// WhoCan is every person, application and group that may do c to object.
	WhoCan(ctx context.Context, object string, c Capability) ([]Reach, error)
}
