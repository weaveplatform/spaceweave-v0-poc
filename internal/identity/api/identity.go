// Package api publishes the Identity module's contracts: who is making a
// request, what they may do, and the people, roles and tokens an
// administrator manages.
//
// People sign in with a session cookie; tools present a personal token
// (acting as its owner) or an application token (acting as itself, with the
// capabilities an administrator gave it). Every request carries a Principal
// in its context, and a handler asks it, not the request, what is allowed.
package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// The principal and its capabilities are the kernel's, so every module
// can ask what a request may do; Identity is what decides it.
type (
	Capability = kernel.Capability
	Kind       = kernel.Kind
	Via        = kernel.Via
	Principal  = kernel.Principal
)

// Capabilities.
const (
	PlansView      = kernel.PlansView
	PlansEdit      = kernel.PlansEdit
	PlansReview    = kernel.PlansReview
	PlacesManage   = kernel.PlacesManage
	BrandingManage = kernel.BrandingManage
	IdentityManage = kernel.IdentityManage
	SystemView     = kernel.SystemView
	TokensOwn      = kernel.TokensOwn
)

// Kinds and ways in.
const (
	KindUser        = kernel.KindUser
	KindApplication = kernel.KindApplication
	KindAnonymous   = kernel.KindAnonymous
	ViaSession      = kernel.ViaSession
	ViaToken        = kernel.ViaToken
	ViaAnonymous    = kernel.ViaAnonymous
)

// Capabilities are every capability, in the order forms list them.
var Capabilities = kernel.Capabilities

// Context helpers.
var (
	WithPrincipal = kernel.WithPrincipal
	PrincipalFrom = kernel.PrincipalFrom
	Require       = kernel.Require
)

// Status is where a person's account stands.
type Status string

// Statuses. An invited person has not yet chosen a password; a disabled one
// cannot sign in, and their sessions and tokens stop working at once.
const (
	StatusInvited  Status = "invited"
	StatusActive   Status = "active"
	StatusDisabled Status = "disabled"
)

// Statuses are the accepted statuses.
var Statuses = []Status{StatusInvited, StatusActive, StatusDisabled}

// Source is who owns a person's record.
type Source string

// Sources.
const (
	SourceLocal Source = "local"
)

// User is a person who can sign in.
type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	Name         string     `json:"name"`
	Status       Status     `json:"status"`
	Source       Source     `json:"source"`
	Roles        []string   `json:"roles"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastSignInAt *time.Time `json:"lastSignInAt,omitempty"`
	Version      int        `json:"version"`
}

// UserInput is what an administrator sets on a person.
type UserInput struct {
	Email string   `json:"email"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

// UserUpdate changes a person; nil fields are left as they are.
type UserUpdate struct {
	Name   *string   `json:"name,omitempty"`
	Status *Status   `json:"status,omitempty"`
	Roles  *[]string `json:"roles,omitempty"`
}

// UserQuery filters and pages the people list.
type UserQuery struct {
	// Text matches the email or name, ignoring case.
	Text   string
	Status Status
	// Start counts from 0; Count is at most 200, 50 when 0.
	Start, Count int
}

// UserPage is one page of people and how many match in all.
type UserPage struct {
	Users []User `json:"users"`
	Total int    `json:"total"`
}

// Role is a named set of capabilities. Built-in roles can't be changed.
type Role struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Description  string       `json:"description,omitempty"`
	Capabilities []Capability `json:"capabilities"`
	BuiltIn      bool         `json:"builtIn"`
	Version      int          `json:"version"`
}

// RoleInput is what an administrator sets on a custom role.
type RoleInput struct {
	Name         string       `json:"name"`
	Description  string       `json:"description,omitempty"`
	Capabilities []Capability `json:"capabilities"`
}

// Built-in role ids.
const (
	RoleAdministrator = "administrator"
	RoleEditor        = "editor"
	RoleViewer        = "viewer"
)

// TokenKind is whose authority a token carries.
type TokenKind string

// Token kinds.
const (
	TokenPersonal    TokenKind = "personal"
	TokenApplication TokenKind = "application"
)

// Token describes an issued token; its secret is shown once, when issued.
type Token struct {
	ID   string    `json:"id"`
	Kind TokenKind `json:"kind"`
	Name string    `json:"name"`
	// Hint is the secret's first characters, so a person can tell which
	// token a leaked or logged secret is.
	Hint string `json:"hint"`
	// OwnerID is the person a personal token acts as.
	OwnerID string `json:"ownerId,omitempty"`
	// Capabilities are an application token's; a personal token has its
	// owner's.
	Capabilities []Capability `json:"capabilities,omitempty"`
	CreatedBy    string       `json:"createdBy"`
	CreatedAt    time.Time    `json:"createdAt"`
	ExpiresAt    *time.Time   `json:"expiresAt,omitempty"`
	LastUsedAt   *time.Time   `json:"lastUsedAt,omitempty"`
}

// TokenInput asks for a token. ExpiresIn 0 means it never expires.
type TokenInput struct {
	Name         string        `json:"name"`
	ExpiresIn    time.Duration `json:"-"`
	Capabilities []Capability  `json:"capabilities,omitempty"`
}

// Issued is a new token and its secret.
type Issued struct {
	Token  Token  `json:"token"`
	Secret string `json:"secret"`
}

// Settings are the installation's sign-in rules.
type Settings struct {
	// AnonymousViewing lets people who haven't signed in see approved
	// floor plans and places, and nothing else.
	AnonymousViewing bool `json:"anonymousViewing"`
	// SessionIdle ends a session nobody has used for this long;
	// SessionMax ends any session this long after sign-in.
	SessionIdle time.Duration `json:"-"`
	SessionMax  time.Duration `json:"-"`
	Version     int           `json:"version"`
}

// Code is a one-time code and when it stops working: an invitation, a
// password reset, or the code that claims a fresh installation.
type Code struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Credentials sign a person in with a password.
type Credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// SetupInput claims a fresh installation and creates its first
// administrator.
type SetupInput struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// AcceptInput uses an invitation or reset code to choose a password.
type AcceptInput struct {
	Code     string `json:"code"`
	Name     string `json:"name,omitempty"`
	Password string `json:"password"`
}

// Session is a signed-in browser. Secret goes in the cookie and nowhere else.
type Session struct {
	Secret    string
	ExpiresAt time.Time
	Principal Principal
}

// AuditEntry is one change made to identity, by whom.
type AuditEntry struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Authenticator works out who a request is from.
type Authenticator interface {
	// Session is the principal a session cookie's secret belongs to, and
	// extends the session's idle time. ErrUnauthenticated when it is
	// unknown, expired or its person can no longer sign in.
	Session(ctx context.Context, secret string) (Principal, error)
	// Token is the principal a bearer token acts as.
	Token(ctx context.Context, secret string) (Principal, error)
	// Anonymous is the principal of a request with no credentials: one
	// that may view plans when the installation allows it, otherwise one
	// that may do nothing.
	Anonymous(ctx context.Context) (Principal, error)
}

// Service is what people do with their own identity.
type Service interface {
	Authenticator
	// SetupNeeded reports whether the installation has no administrator
	// yet, so the first-user journey is open.
	SetupNeeded(ctx context.Context) (bool, error)
	// Setup creates the first administrator, if code is the setup code,
	// and signs them in.
	Setup(ctx context.Context, in SetupInput) (Session, error)
	// SignIn checks a password and starts a session.
	SignIn(ctx context.Context, in Credentials) (Session, error)
	// SignOut ends the session secret names.
	SignOut(ctx context.Context, secret string) error
	// Accept uses an invitation or reset code, sets the password and signs in.
	Accept(ctx context.Context, in AcceptInput) (Session, error)
	// Me is the signed-in person or application, with their roles.
	Me(ctx context.Context) (Principal, []string, error)
	// Personal tokens of the signed-in person.
	MyTokens(ctx context.Context) ([]Token, error)
	CreateMyToken(ctx context.Context, in TokenInput) (Issued, error)
	RevokeMyToken(ctx context.Context, id string) error
}

// Admin is what an administrator does. Every call checks the context's
// principal has IdentityManage.
type Admin interface {
	Users(ctx context.Context, q UserQuery) (UserPage, error)
	User(ctx context.Context, id string) (User, error)
	// Invite adds a person and returns the code they choose a password with.
	Invite(ctx context.Context, in UserInput) (User, Code, error)
	UpdateUser(ctx context.Context, id string, basedOn int, in UserUpdate) (User, error)
	// ResetPassword returns a code the person chooses a new password with,
	// and ends their sessions.
	ResetPassword(ctx context.Context, id string) (Code, error)

	Roles(ctx context.Context) ([]Role, error)
	CreateRole(ctx context.Context, in RoleInput) (Role, error)
	UpdateRole(ctx context.Context, id string, basedOn int, in RoleInput) (Role, error)
	DeleteRole(ctx context.Context, id string, basedOn int) error

	Settings(ctx context.Context) (Settings, error)
	UpdateSettings(ctx context.Context, basedOn int, in Settings) (Settings, error)

	ApplicationTokens(ctx context.Context) ([]Token, error)
	CreateApplicationToken(ctx context.Context, in TokenInput) (Issued, error)
	RevokeApplicationToken(ctx context.Context, id string) error

	Audit(ctx context.Context, limit int) ([]AuditEntry, error)
}

// Errors.
var (
	// ErrUnauthenticated: no credentials, or ones that don't work.
	ErrUnauthenticated = kernel.ErrUnauthenticated
	// ErrForbidden: signed in, but without the capability.
	ErrForbidden = kernel.ErrForbidden
	// ErrLocked: too many wrong passwords; try again after a while.
	ErrLocked   = errors.New("identity: sign-in suspended")
	ErrNotFound = kernel.Mark(kernel.ErrNotFound, "identity: not found")
	ErrStale    = kernel.Mark(kernel.ErrStale, "identity: changed since it was read")
	ErrConflict = kernel.Mark(kernel.ErrConflict, "identity: conflict")
	ErrInvalid  = kernel.Mark(kernel.ErrInvalid, "identity: invalid")
	// ErrSetupDone: the installation already has its first administrator.
	// It is not found: the setup routes are gone once someone has set up.
	ErrSetupDone = kernel.Mark(kernel.ErrNotFound, "identity: already set up")
)

// LockedError says how long sign-in is suspended for.
type LockedError struct{ Until time.Time }

func (e *LockedError) Error() string {
	return fmt.Sprintf("%v until %s", ErrLocked, e.Until.UTC().Format(time.RFC3339))
}

// Is makes errors.Is(err, ErrLocked) true.
func (e *LockedError) Is(target error) bool { return target == ErrLocked }

// ConflictError says why a change was refused; its Kind is ErrConflict.
type ConflictError = kernel.Conflict

// InvalidError lists every problem with an input; its Kind is ErrInvalid.
type InvalidError = kernel.Invalid
