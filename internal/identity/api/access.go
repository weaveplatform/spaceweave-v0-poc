package api

import (
	"context"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Places and grants, from the kernel.
type (
	Place      = kernel.Place
	PlaceKind  = kernel.PlaceKind
	PlaceTree  = kernel.PlaceTree
	Grant      = kernel.Grant
	Decision   = kernel.Decision
	Scope      = kernel.Scope
	Authorizer = kernel.Authorizer
)

// Principal types an assignment can name.
const (
	PrincipalUser        = "user"
	PrincipalGroup       = "group"
	PrincipalApplication = "application"
)

// PrincipalTypes are the kinds of principal a role can be assigned to.
var PrincipalTypes = []string{PrincipalUser, PrincipalGroup, PrincipalApplication}

// Origins of an assignment.
const (
	// OriginDirect: made by an administrator.
	OriginDirect = "direct"
	// OriginIdP: given by a provider's group mapping, and worked out again
	// at each sign-in.
	OriginIdP = "idp"
)

// Assignment gives a role to a person, a group or an application, at a
// place, which it covers with everything beneath it, between optional
// dates. It is the only way anything is granted.
type Assignment struct {
	ID            string `json:"id"`
	PrincipalType string `json:"principalType"`
	PrincipalID   string `json:"principalId"`
	// PrincipalName is the person's, group's or application's name, for
	// lists; empty when it no longer exists.
	PrincipalName string     `json:"principalName,omitempty"`
	RoleID        string     `json:"roleId"`
	Scope         Place      `json:"scope"`
	ValidFrom     *time.Time `json:"validFrom,omitempty"`
	ValidUntil    *time.Time `json:"validUntil,omitempty"`
	Origin        string     `json:"origin"`
	CreatedBy     string     `json:"createdBy,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
}

// AssignmentInput is what an administrator sets on a new assignment.
type AssignmentInput struct {
	PrincipalType string     `json:"principalType"`
	PrincipalID   string     `json:"principalId"`
	RoleID        string     `json:"roleId"`
	Scope         Place      `json:"scope"`
	ValidFrom     *time.Time `json:"validFrom,omitempty"`
	ValidUntil    *time.Time `json:"validUntil,omitempty"`
}

// AssignmentQuery narrows a list of assignments; empty fields match all.
type AssignmentQuery struct {
	PrincipalType string
	PrincipalID   string
	RoleID        string
}

// CheckInput asks whether someone may use a capability at a place.
type CheckInput struct {
	UserID     string     `json:"userId"`
	Capability Capability `json:"capability"`
	Place      Place      `json:"place"`
	// At is when to ask about; empty is now.
	At *time.Time `json:"at,omitempty"`
}

// Permission is where a principal holds one capability now.
type Permission struct {
	Capability Capability `json:"capability"`
	// Everywhere: held at the organisation.
	Everywhere bool    `json:"everywhere"`
	Places     []Place `json:"places"`
}

// Access is what an administrator does with role assignments. Every call
// needs IdentityManage at the organisation.
type Access interface {
	Assignments(ctx context.Context, q AssignmentQuery) ([]Assignment, error)
	CreateAssignment(ctx context.Context, in AssignmentInput) (Assignment, error)
	DeleteAssignment(ctx context.Context, id string) error
	// Groups are the groups people were in at their last sign-in, and
	// those provider mappings name: what a role can be assigned to.
	Groups(ctx context.Context) ([]string, error)
	// Check answers for someone else, with the assignments that allowed it.
	Check(ctx context.Context, in CheckInput) (Decision, error)
}

// Permissions are where the signed-in principal holds each capability.
type Permissions interface {
	MyPermissions(ctx context.Context) ([]Permission, error)
}
