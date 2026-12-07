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
	// SourceOIDC is a person created when they first signed in through an
	// OpenID Connect provider.
	SourceOIDC Source = "oidc"
)

// User is a person who can sign in.
type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	Name         string     `json:"name"`
	Status       Status     `json:"status"`
	Source       Source     `json:"source"`
	Roles        []string   `json:"roles"`
	SRN          kernel.SRN `json:"srn,omitempty"`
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

// Role is a user group: its members hold the policies attached to it.
// Built-in groups can't be renamed or deleted.
type Role struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	BuiltIn     bool       `json:"builtIn"`
	SRN         kernel.SRN `json:"srn,omitempty"`
	Version     int        `json:"version"`
	// MemberCount and Policies (the names of its attached managed
	// policies) are filled in by the group list.
	MemberCount int      `json:"memberCount"`
	Policies    []string `json:"policies"`
}

// RoleInput is what an administrator sets on a custom group.
type RoleInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// GroupMember is a person in a group. AddedAt is unknown for memberships
// made before it was recorded.
type GroupMember struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Email   string     `json:"email"`
	Status  Status     `json:"status"`
	AddedAt *time.Time `json:"addedAt,omitempty"`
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
	OwnerID    string     `json:"ownerId,omitempty"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	SRN        kernel.SRN `json:"srn,omitempty"`
}

// TokenInput asks for a token. ExpiresIn 0 means it never expires.
type TokenInput struct {
	Name      string        `json:"name"`
	ExpiresIn time.Duration `json:"-"`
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
	// LocalSignIn lets people sign in with a password. Turned off, only
	// administrators may, so whoever runs the server can always get back
	// in when single sign-on breaks.
	LocalSignIn bool `json:"localSignIn"`
	Version     int  `json:"version"`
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

// ProviderKind is the protocol a single sign-on provider speaks.
type ProviderKind string

// Provider kinds.
const (
	ProviderOIDC ProviderKind = "oidc"
)

// Vendor is whose identity provider it is. It decides what the admin page
// asks for and, for Google, how domains are checked and where groups come
// from; any other OpenID Connect provider is VendorOIDC.
type Vendor string

// Vendors.
const (
	VendorEntra  Vendor = "entra"
	VendorGoogle Vendor = "google"
	VendorOkta   Vendor = "okta"
	VendorOIDC   Vendor = "oidc"
)

// Vendors are the vendors there are, in the order the admin page offers
// them.
var Vendors = []Vendor{VendorEntra, VendorGoogle, VendorOkta, VendorOIDC}

// GoogleIssuer is Google's one issuer, for every Workspace and Cloud
// Identity organisation.
const GoogleIssuer = "https://accounts.google.com"

// Claims names the ID token claims a provider's details are read from.
// Empty names take the defaults: email, name and groups.
type Claims struct {
	Email  string `json:"email,omitempty"`
	Name   string `json:"name,omitempty"`
	Groups string `json:"groups,omitempty"`
}

// GroupRole grants a role to everyone in one of the provider's groups.
// Group is what the groups claim carries: for Microsoft Entra ID, the
// group's object id.
type GroupRole struct {
	Group string `json:"group"`
	Role  string `json:"role"`
}

// Provider is a single sign-on provider people can sign in through.
type Provider struct {
	ID     string       `json:"id"`
	Kind   ProviderKind `json:"kind"`
	Vendor Vendor       `json:"vendor"`
	// Name is what the sign-in button says: "Sign in with <Name>".
	Name     string `json:"name"`
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	// SecretSet says whether a client secret is stored; the secret itself
	// is never shown again.
	SecretSet bool     `json:"secretSet"`
	Scopes    []string `json:"scopes"`
	Claims    Claims   `json:"claims"`
	// Domains, when set, are the only email domains that may sign in.
	Domains []string `json:"domains"`
	// CreateUsers makes an account for someone the provider vouches for
	// who has none yet; otherwise only people already here may sign in.
	CreateUsers bool `json:"createUsers"`
	// LinkByEmail lets someone sign in to the account that already has
	// their email address. Only for a provider that owns the addresses it
	// asserts, such as an organisation's own tenant: anyone who can make
	// an account there with someone's address could otherwise become them.
	LinkByEmail bool `json:"linkByEmail"`
	// DefaultRoles are held by everyone who signs in through the
	// provider; GroupRoles add roles by group. Both are worked out again
	// at every sign-in.
	DefaultRoles []string    `json:"defaultRoles"`
	GroupRoles   []GroupRole `json:"groupRoles"`
	// GoogleGroups reads a Google person's groups from Google's Cloud
	// Identity API at each sign-in, since Google's ID token carries none.
	// DirectoryKeySet says whether a service account key is stored for it;
	// without one the server's own Google credentials are used.
	GoogleGroups    bool      `json:"googleGroups"`
	DirectoryKeySet bool      `json:"directoryKeySet"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"createdAt"`
	Version         int       `json:"version"`
}

// ProviderInput is what an administrator sets on a provider. A nil
// ClientSecret keeps the stored one; "" removes it, for a public client.
type ProviderInput struct {
	Vendor       Vendor      `json:"vendor,omitempty"`
	Name         string      `json:"name"`
	Issuer       string      `json:"issuer"`
	ClientID     string      `json:"clientId"`
	ClientSecret *string     `json:"clientSecret,omitempty"`
	Scopes       []string    `json:"scopes,omitempty"`
	Claims       Claims      `json:"claims"`
	Domains      []string    `json:"domains,omitempty"`
	CreateUsers  bool        `json:"createUsers"`
	LinkByEmail  bool        `json:"linkByEmail"`
	DefaultRoles []string    `json:"defaultRoles,omitempty"`
	GroupRoles   []GroupRole `json:"groupRoles,omitempty"`
	GoogleGroups bool        `json:"googleGroups,omitempty"`
	// DirectoryKey is a Google service account's JSON key: nil keeps the
	// stored one and "" removes it.
	DirectoryKey *string `json:"directoryKey,omitempty"`
	Enabled      bool    `json:"enabled"`
}

// ProviderCheck is what reading a provider's discovery document found.
type ProviderCheck struct {
	OK       bool     `json:"ok"`
	Issuer   string   `json:"issuer"`
	Problems []string `json:"problems"`
}

// SignInOptions are the ways the sign-in page offers.
type SignInOptions struct {
	LocalSignIn bool             `json:"localSignIn"`
	Providers   []ProviderButton `json:"providers"`
}

// ProviderButton is an enabled provider as the sign-in page shows it.
type ProviderButton struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// The browser's single sign-on addresses: it starts at SSOStartPath plus
// the provider's id, and the provider sends it back to CallbackPath, which
// is the redirect URI to register with the provider.
const (
	SSOStartPath = "/auth/sign-in/"
	CallbackPath = "/auth/oidc/callback"
)

// SSOStart is a single sign-on begun: the browser goes to RedirectTo,
// carrying Secret in a short-lived cookie until it comes back.
type SSOStart struct {
	RedirectTo string
	Secret     string
	ExpiresAt  time.Time
}

// SSOReturn is the browser back from the provider: the cookie's secret
// and the callback's query.
type SSOReturn struct {
	Secret, State, Code string
	// Error is the provider's error parameter, when it refused.
	Error string
}

// SSOError is why a single sign-on was refused. Reason is a short code
// the sign-in page explains; the detail goes only to the log and audit.
type SSOError struct {
	Reason string
	Detail string
}

func (e *SSOError) Error() string {
	return "identity: single sign-on refused: " + e.Reason + ": " + e.Detail
}

// Reasons a single sign-on is refused.
const (
	SSOUnavailable = "unavailable" // no such provider, or it is turned off
	SSOExpired     = "expired"     // the attempt is unknown, used or too old
	SSODenied      = "denied"      // the provider said no
	SSOFailed      = "failed"      // the provider's answer didn't check out
	SSONoEmail     = "no-email"    // the provider gave no usable email address
	SSODomain      = "domain"      // the email's domain may not sign in
	SSONoAccount   = "no-account"  // nobody here, and the provider doesn't create people
	SSOTaken       = "taken"       // the email belongs to an account the provider may not sign in to
	SSODisabled    = "disabled"    // the account is disabled
)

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
	// SignInOptions are the ways the sign-in page offers.
	SignInOptions(ctx context.Context) (SignInOptions, error)
	// StartSSO begins signing in through a provider; redirectURI is the
	// callback the provider sends the browser back to, and next where to
	// go once signed in.
	StartSSO(ctx context.Context, providerID, redirectURI, next string) (SSOStart, error)
	// FinishSSO checks the provider's answer and signs the person in,
	// returning where to go next. Refusals are *SSOError.
	FinishSSO(ctx context.Context, in SSOReturn) (Session, string, error)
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
	// Members are a group's people; AddMembers and RemoveMember change
	// them, refusing to remove the last active administrator.
	Members(ctx context.Context, groupID string) ([]GroupMember, error)
	AddMembers(ctx context.Context, groupID string, userIDs []string) ([]GroupMember, error)
	RemoveMember(ctx context.Context, groupID, userID string) error

	Settings(ctx context.Context) (Settings, error)
	UpdateSettings(ctx context.Context, basedOn int, in Settings) (Settings, error)

	ApplicationTokens(ctx context.Context) ([]Token, error)
	CreateApplicationToken(ctx context.Context, in TokenInput) (Issued, error)
	RevokeApplicationToken(ctx context.Context, id string) error

	Providers(ctx context.Context) ([]Provider, error)
	Provider(ctx context.Context, id string) (Provider, error)
	CreateProvider(ctx context.Context, in ProviderInput) (Provider, error)
	UpdateProvider(ctx context.Context, id string, basedOn int, in ProviderInput) (Provider, error)
	// DeleteProvider removes a provider and the links people had to it;
	// the people keep their accounts.
	DeleteProvider(ctx context.Context, id string, basedOn int) error
	// CheckProvider reads the provider's discovery document.
	CheckProvider(ctx context.Context, id string) (ProviderCheck, error)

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
	// ErrLocalOff: password sign-in is turned off for this person.
	ErrLocalOff = kernel.Mark(kernel.ErrForbidden, "identity: password sign-in is turned off")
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
