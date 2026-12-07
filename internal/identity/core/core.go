// Package core holds the Identity module's rules: what a valid person,
// password and role are, what each built-in role may do, how secrets are
// made and stored, and how long sessions, codes and lockouts last. It does
// no I/O.
package core

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"io"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Limits. The admin page's forms (js/admin/model.js) check the same ones.
const (
	MaxName          = 80
	MaxEmail         = 254
	MinPassword      = 12
	MaxPassword      = 256 // bounds the hashing work one request can ask for
	MaxRoleName      = 60
	MaxDescription   = 200
	MaxTokenName     = 80
	MaxTokenLifetime = 366 * 24 * time.Hour
)

// Lifetimes.
const (
	InviteFor  = 72 * time.Hour
	ResetFor   = time.Hour
	SessionMin = 5 * time.Minute
	// DefaultSessionIdle and DefaultSessionMax are the settings before an
	// administrator changes them.
	DefaultSessionIdle = 8 * time.Hour
	DefaultSessionMax  = 7 * 24 * time.Hour
	MaxSessionMax      = 90 * 24 * time.Hour
	// TouchEvery bounds how often a session's last use is written, so
	// browsing doesn't write to the database on every request.
	TouchEvery = time.Minute
)

// DefaultSettings are the sign-in rules of a new installation.
func DefaultSettings() api.Settings {
	return api.Settings{SessionIdle: DefaultSessionIdle, SessionMax: DefaultSessionMax, LocalSignIn: true}
}

// BuiltInRoles are the roles every installation has. They can't be changed,
// so an administrator can't lock everyone out by editing Administrator.
func BuiltInRoles() []api.Role {
	return []api.Role{
		{
			ID: api.RoleAdministrator, Name: "Administrator", BuiltIn: true, Version: 1,
			Description:  "Everything, including people, roles and sign-in",
			Capabilities: slices.Clone(api.Capabilities),
		},
		{
			ID: api.RoleEditor, Name: "Editor", BuiltIn: true, Version: 1,
			Description:  "Upload, lay out and review floor plans",
			Capabilities: []api.Capability{api.PlansView, api.PlansEdit, api.PlansReview, api.TokensOwn},
		},
		{
			ID: api.RoleReviewer, Name: "Reviewer", BuiltIn: true, Version: 1,
			Description:  "See floor plans and approve them or send them back",
			Capabilities: []api.Capability{api.PlansView, api.PlansReview},
		},
		{
			ID: api.RoleViewer, Name: "Viewer", BuiltIn: true, Version: 1,
			Description:  "See approved floor plans",
			Capabilities: []api.Capability{api.PlansView},
		},
	}
}

// Effective is every capability the roles grant, in the canonical order.
func Effective(roles []api.Role) []api.Capability {
	held := map[api.Capability]bool{}
	for _, r := range roles {
		for _, c := range r.Capabilities {
			held[c] = true
		}
	}
	out := []api.Capability{}
	for _, c := range api.Capabilities {
		if held[c] {
			out = append(out, c)
		}
	}
	return out
}

// Email folds an address so two spellings of one mailbox are one person.
// Only the domain is case-insensitive by the standard, but no mail system
// in use treats the local part's case as significant either.
func Email(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// CheckUser lists what is wrong with a person's details.
func CheckUser(in api.UserInput, roles []api.Role) []string {
	var p []string
	p = append(p, checkName("name", in.Name, MaxName)...)
	if e := Email(in.Email); e == "" {
		p = append(p, "email is required")
	} else if !validEmail(e) {
		p = append(p, "email must be an address like name@example.com")
	}
	p = append(p, CheckRoles(in.Roles, roles)...)
	return p
}

// CheckRoles lists role ids that aren't roles, or are repeated.
func CheckRoles(ids []string, roles []api.Role) []string {
	var p []string
	seen := map[string]bool{}
	for _, id := range ids {
		switch {
		case seen[id]:
			p = append(p, fmt.Sprintf("role %q is listed twice", id))
		case !slices.ContainsFunc(roles, func(r api.Role) bool { return r.ID == id }):
			p = append(p, fmt.Sprintf("role %q does not exist", id))
		}
		seen[id] = true
	}
	return p
}

func validEmail(e string) bool {
	if len(e) > MaxEmail || strings.ContainsAny(e, " <>\"") {
		return false
	}
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e {
		return false
	}
	_, domain, _ := strings.Cut(e, "@")
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func checkName(field, s string, maxLen int) []string {
	switch {
	case strings.TrimSpace(s) == "":
		return []string{field + " is required"}
	case s != strings.TrimSpace(s):
		return []string{field + " must not start or end with spaces"}
	case utf8.RuneCountInString(s) > maxLen:
		return []string{fmt.Sprintf("%s must be at most %d characters", field, maxLen)}
	case strings.ContainsFunc(s, unicode.IsControl):
		return []string{field + " must be one line"}
	}
	return nil
}

// CheckPassword lists what is wrong with a new password. Length is the rule
// that matters (NIST SP 800-63B); composition rules only make passwords
// predictable, so there are none.
func CheckPassword(password, email string) []string {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPassword:
		return []string{fmt.Sprintf("password must be at least %d characters", MinPassword)}
	case len(password) > MaxPassword:
		return []string{fmt.Sprintf("password must be at most %d bytes", MaxPassword)}
	case email != "" && strings.EqualFold(password, email):
		return []string{"password must not be your email address"}
	}
	return nil
}

// CheckRole lists what is wrong with a custom role. others are the roles it
// must not share a name with.
func CheckRole(in api.RoleInput, others []api.Role) []string {
	p := checkName("name", in.Name, MaxRoleName)
	if utf8.RuneCountInString(in.Description) > MaxDescription {
		p = append(p, fmt.Sprintf("description must be at most %d characters", MaxDescription))
	}
	for _, o := range others {
		if strings.EqualFold(o.Name, strings.TrimSpace(in.Name)) {
			p = append(p, fmt.Sprintf("a role is already called %q", o.Name))
		}
	}
	return append(p, CheckCapabilities(in.Capabilities, true)...)
}

// CheckCapabilities lists unknown or repeated capabilities.
func CheckCapabilities(cs []api.Capability, required bool) []string {
	var p []string
	if required && len(cs) == 0 {
		p = append(p, "at least one capability is required")
	}
	seen := map[api.Capability]bool{}
	for _, c := range cs {
		switch {
		case !slices.Contains(api.Capabilities, c):
			p = append(p, fmt.Sprintf("capability %q does not exist", c))
		case seen[c]:
			p = append(p, fmt.Sprintf("capability %q is listed twice", c))
		}
		seen[c] = true
	}
	return p
}

// CheckToken lists what is wrong with a token request.
func CheckToken(in api.TokenInput, kind api.TokenKind) []string {
	p := checkName("name", in.Name, MaxTokenName)
	if in.ExpiresIn < 0 || in.ExpiresIn > MaxTokenLifetime {
		p = append(p, "a token lasts at most 366 days")
	}
	switch kind {
	case api.TokenApplication:
		p = append(p, CheckCapabilities(in.Capabilities, true)...)
	default:
		if len(in.Capabilities) > 0 {
			p = append(p, "a personal token has its owner's capabilities; it takes none of its own")
		}
	}
	return p
}

// CheckSettings lists what is wrong with sign-in settings.
func CheckSettings(s api.Settings) []string {
	var p []string
	if s.SessionIdle < SessionMin || s.SessionIdle > s.SessionMax {
		p = append(p, "sessions must last at least 5 minutes idle, and no longer idle than in all")
	}
	if s.SessionMax > MaxSessionMax {
		p = append(p, "sessions last at most 90 days")
	}
	return p
}

// Secret prefixes say what a secret is at a glance, and let secret scanners
// find a leaked one.
const (
	PrefixSession     = "sws_"
	PrefixPersonal    = "swp_"
	PrefixApplication = "swa_"
)

var encoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewSecret is prefix and 160 random bits from random, enough that guessing
// one is hopeless and short enough to paste.
func NewSecret(random io.Reader, prefix string) (string, error) {
	b := make([]byte, 20)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return prefix + encoding.EncodeToString(b), nil
}

// NewCode is a one-time code people type or paste: 20 characters in groups
// of five, from 100 random bits.
func NewCode(random io.Reader) (string, error) {
	b := make([]byte, 13)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	s := strings.ToUpper(encoding.EncodeToString(b))[:20]
	return s[:5] + "-" + s[5:10] + "-" + s[10:15] + "-" + s[15:], nil
}

// NormaliseCode undoes what people do to a code when they type it: spaces,
// lower case, missing dashes.
func NormaliseCode(s string) string {
	s = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s))
	if len(s) != 20 {
		return s
	}
	return s[:5] + "-" + s[5:10] + "-" + s[10:15] + "-" + s[15:]
}

// Digest is what is stored of a secret: SHA-256 is enough because the
// secret is random, not chosen by a person, so it can't be guessed from a
// list; and it lets a secret be found by its digest.
func Digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// Hint is the start of a secret, kept to tell tokens apart.
func Hint(secret string) string {
	if len(secret) <= 8 {
		return secret
	}
	return secret[:8]
}

// TokenKindOf is the kind of token a bearer secret claims to be.
func TokenKindOf(secret string) (api.TokenKind, bool) {
	switch {
	case strings.HasPrefix(secret, PrefixPersonal):
		return api.TokenPersonal, true
	case strings.HasPrefix(secret, PrefixApplication):
		return api.TokenApplication, true
	}
	return "", false
}

// Lockout: after LockAfter wrong passwords in a row sign-in is suspended
// for a minute, doubling with each further wrong one, up to an hour. It
// slows guessing without letting someone lock a person out for long.
const (
	LockAfter = 10
	lockFirst = time.Minute
	lockMax   = time.Hour
)

// LockFor is how long to suspend sign-in after failures wrong passwords.
func LockFor(failures int) time.Duration {
	if failures < LockAfter {
		return 0
	}
	d := lockFirst
	for range failures - LockAfter {
		d *= 2
		if d >= lockMax {
			return lockMax
		}
	}
	return d
}

// SessionEnds is when a session stops working: idle after its last use, or
// at its absolute end, whichever is first.
func SessionEnds(created, lastUsed time.Time, s api.Settings) time.Time {
	idle, absolute := lastUsed.Add(s.SessionIdle), created.Add(s.SessionMax)
	if idle.Before(absolute) {
		return idle
	}
	return absolute
}

// Slug is an id made from a name: lower case, dashes between words.
func Slug(name string) string { return kernel.Slug(name, "role") }
