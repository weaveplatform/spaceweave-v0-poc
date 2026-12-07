// Package store keeps the Identity module's records in its own tables
// (identity_*), on whichever database the module is given: the shared one,
// or one of its own so the product's login can't read password hashes and
// token digests.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

//go:embed migrations
var migrations embed.FS

// Migrations are the module's tables.
func Migrations() sqldb.Migrations {
	sub, _ := fs.Sub(migrations, "migrations")
	return sqldb.Migrations{Module: "identity", FS: sub}
}

// Store reads and writes identity records. Its methods join the
// transaction their context carries (DB.Tx), so the module can make several
// changes atomically.
type Store struct{ db *sqldb.DB }

// New is a store over db, which has the module's migrations applied.
func New(db *sqldb.DB) *Store { return &Store{db: db} }

// Tx runs fn in one transaction.
func (s *Store) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn) //nolint:wrapcheck // fn's own errors
}

// ms is t as stored; nullMS is an optional time.
func ms(t time.Time) int64 { return t.UnixMilli() }

func nullMS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func fromMS(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func affected(res sql.Result) (int64, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return n, nil
}

func wrap(what string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return api.ErrNotFound
	case errors.Is(err, sqldb.ErrConflict):
		return fmt.Errorf("%s: %w", what, api.ErrConflict)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// UserRecord is a person as stored, with what only the module sees.
type UserRecord struct {
	api.User
	PasswordHash string
	FailedLogins int
	LockedUntil  *time.Time
}

const userColumns = "id, email, name, status, source, password_hash, failed_logins, locked_until, " +
	"last_sign_in_at, created_at, version"

func scanUser(row interface{ Scan(...any) error }) (UserRecord, error) {
	var (
		u                UserRecord
		hash             sql.NullString
		locked, signedIn sql.NullInt64
		created          int64
	)
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Status, &u.Source, &hash, &u.FailedLogins,
		&locked, &signedIn, &created, &u.Version)
	if err != nil {
		return u, err //nolint:wrapcheck // wrapped by the caller
	}
	u.PasswordHash = hash.String
	u.LockedUntil = fromMS(locked)
	u.LastSignInAt = fromMS(signedIn)
	u.CreatedAt = time.UnixMilli(created).UTC()
	u.Roles = []string{}
	u.SRN = kernel.IdentitySRN(kernel.ResUser, u.ID)
	return u, nil
}

// CountUsers is how many people there are.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, "SELECT count(*) FROM identity_users").Scan(&n)
	return n, wrap("count users", err)
}

// UserByID is one person, with their roles.
func (s *Store) UserByID(ctx context.Context, id string) (UserRecord, error) {
	u, err := scanUser(s.db.QueryRow(ctx, "SELECT "+userColumns+" FROM identity_users WHERE id = ?", id))
	if err != nil {
		return u, wrap("read user", err)
	}
	u.Roles, err = s.RolesOf(ctx, u.ID)
	return u, err
}

// UserByEmail is the person with the folded email, with their roles.
func (s *Store) UserByEmail(ctx context.Context, email string) (UserRecord, error) {
	u, err := scanUser(s.db.QueryRow(ctx, "SELECT "+userColumns+" FROM identity_users WHERE email = ?", email))
	if err != nil {
		return u, wrap("read user", err)
	}
	u.Roles, err = s.RolesOf(ctx, u.ID)
	return u, err
}

// Users is a page of people, newest first, and how many match.
func (s *Store) Users(ctx context.Context, q api.UserQuery) ([]api.User, int, error) {
	where, args := "1 = 1", []any{}
	if q.Text != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(q.Text)) + "%"
		where += ` AND (email LIKE ? ESCAPE '\' OR lower(name) LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	if q.Status != "" {
		where += " AND status = ?"
		args = append(args, q.Status)
	}
	var total int
	if err := s.db.QueryRow(ctx, "SELECT count(*) FROM identity_users WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, wrap("count users", err)
	}
	rows, err := s.db.Query(ctx, "SELECT "+userColumns+" FROM identity_users WHERE "+where+
		" ORDER BY created_at DESC, id LIMIT ? OFFSET ?", append(args, q.Count, q.Start)...)
	if err != nil {
		return nil, 0, wrap("list users", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, wrap("list users", err)
		}
		out = append(out, u.User)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, wrap("list users", err)
	}
	for i := range out {
		if out[i].Roles, err = s.RolesOf(ctx, out[i].ID); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// CreateUser adds a person; ErrConflict when the email is taken.
func (s *Store) CreateUser(ctx context.Context, u UserRecord, now time.Time) error {
	var hash any
	if u.PasswordHash != "" {
		hash = u.PasswordHash
	}
	_, err := s.db.Exec(ctx, "INSERT INTO identity_users (id, email, name, status, source, password_hash, "+
		"failed_logins, created_at, updated_at, version) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, 1)",
		u.ID, u.Email, u.Name, u.Status, u.Source, hash, ms(now), ms(now))
	return wrap("create user", err)
}

// SaveUser writes a person's name, status and password, if their version is
// still basedOn, and returns the new version. ErrStale otherwise.
func (s *Store) SaveUser(ctx context.Context, u UserRecord, basedOn int, now time.Time) (int, error) {
	var hash any
	if u.PasswordHash != "" {
		hash = u.PasswordHash
	}
	res, err := s.db.Exec(ctx, "UPDATE identity_users SET name = ?, status = ?, password_hash = ?, "+
		"updated_at = ?, version = version + 1 WHERE id = ? AND version = ?",
		u.Name, u.Status, hash, ms(now), u.ID, basedOn)
	if err != nil {
		return 0, wrap("save user", err)
	}
	if n, err := affected(res); err != nil || n == 0 {
		if err != nil {
			return 0, err
		}
		return 0, api.ErrStale
	}
	return basedOn + 1, nil
}

// RecordSignIn notes a good password: the failure count starts again.
func (s *Store) RecordSignIn(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE identity_users SET failed_logins = 0, locked_until = NULL, "+
		"last_sign_in_at = ? WHERE id = ?", ms(now), id)
	return wrap("record sign-in", err)
}

// RecordFailure counts a wrong password and suspends sign-in until until,
// when it is set, in one statement so concurrent guesses all count.
func (s *Store) RecordFailure(ctx context.Context, id string, until func(failures int) *time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		var n int
		if err := s.db.QueryRow(ctx, "UPDATE identity_users SET failed_logins = failed_logins + 1 "+
			"WHERE id = ? RETURNING failed_logins", id).Scan(&n); err != nil {
			return wrap("record failure", err)
		}
		if t := until(n); t != nil {
			_, err := s.db.Exec(ctx, "UPDATE identity_users SET locked_until = ? WHERE id = ?", ms(*t), id)
			return wrap("record failure", err)
		}
		return nil
	})
}

// RolesOf is the ids of the roles a person holds, in id order.
func (s *Store) RolesOf(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.Query(ctx, "SELECT role_id FROM identity_role_assignments "+
		"WHERE principal_type = 'user' AND principal_id = ? AND scope = 'org' ORDER BY role_id", userID)
	if err != nil {
		return nil, wrap("read roles", err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrap("read roles", err)
		}
		out = append(out, id)
	}
	return out, wrap("read roles", rows.Err())
}

// SetRoles replaces the roles a person holds. Roles they keep keep their
// origin and when they were added; new ones are added at now.
func (s *Store) SetRoles(ctx context.Context, userID string, roles []string, now time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		held, err := s.assignments(ctx, userID)
		if err != nil {
			return err
		}
		for role := range held {
			if !slices.Contains(roles, role) {
				if err := s.RemoveMember(ctx, role, userID); err != nil {
					return err
				}
			}
		}
		for _, r := range roles {
			if _, ok := held[r]; ok {
				continue
			}
			if err := s.addMember(ctx, r, userID, originDirect, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) addMember(ctx context.Context, role, userID, origin string, now time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_role_assignments "+
		"(principal_type, principal_id, role_id, scope, origin, added_at) VALUES ('user', ?, ?, 'org', ?, ?)",
		userID, role, origin, ms(now))
	return wrap("add member", err)
}

// AddMember puts a person in a group; it does nothing if they are in it.
func (s *Store) AddMember(ctx context.Context, role, userID string, now time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		held, err := s.assignments(ctx, userID)
		if err != nil {
			return err
		}
		if _, ok := held[role]; ok {
			return nil
		}
		return s.addMember(ctx, role, userID, originDirect, now)
	})
}

// RemoveMember takes a person out of a group; ErrNotFound if they weren't in it.
func (s *Store) RemoveMember(ctx context.Context, role, userID string) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_role_assignments WHERE principal_type = 'user' "+
		"AND principal_id = ? AND role_id = ?", userID, role)
	return s.existed(res, err, "remove member")
}

// Member is a person in a group, and when they joined if that is known.
type Member struct {
	UserRecord

	AddedAt *time.Time
}

// Members are a group's people, by name.
func (s *Store) Members(ctx context.Context, role string) ([]Member, error) {
	rows, err := s.db.Query(ctx, "SELECT u.id, u.email, u.name, u.status, a.added_at FROM identity_role_assignments a "+
		"JOIN identity_users u ON a.principal_type = 'user' AND u.id = a.principal_id "+
		"WHERE a.role_id = ? ORDER BY lower(u.name), u.id", role)
	if err != nil {
		return nil, wrap("list members", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Member{}
	for rows.Next() {
		var m Member
		var at sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Email, &m.Name, &m.Status, &at); err != nil {
			return nil, wrap("list members", err)
		}
		m.AddedAt = fromMS(at)
		out = append(out, m)
	}
	return out, wrap("list members", rows.Err())
}

// MemberCounts are how many people each group has, by group id.
func (s *Store) MemberCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.Query(ctx, "SELECT role_id, count(*) FROM identity_role_assignments "+
		"WHERE principal_type = 'user' GROUP BY role_id")
	if err != nil {
		return nil, wrap("count members", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, wrap("count members", err)
		}
		out[id] = n
	}
	return out, wrap("count members", rows.Err())
}

// SyncRoles makes a person's provider-given roles exactly roles: those
// no longer given go, unless an administrator gave them too, and new ones
// are added. It reports whether anything changed.
func (s *Store) SyncRoles(ctx context.Context, userID string, roles []string, now time.Time) (bool, error) {
	changed := false
	err := s.Tx(ctx, func(ctx context.Context) error {
		held, err := s.assignments(ctx, userID)
		if err != nil {
			return err
		}
		for role, origin := range held {
			if origin == originIdP && !slices.Contains(roles, role) {
				if _, err := s.db.Exec(ctx, "DELETE FROM identity_role_assignments WHERE principal_type = 'user' "+
					"AND principal_id = ? AND role_id = ?", userID, role); err != nil {
					return wrap("sync roles", err)
				}
				changed = true
			}
		}
		for _, role := range roles {
			if _, ok := held[role]; ok {
				continue
			}
			if err := s.addMember(ctx, role, userID, originIdP, now); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	return changed, err
}

// Role origins: given by an administrator, or by a provider's groups.
const (
	originDirect = "direct"
	originIdP    = "idp"
)

func (s *Store) assignments(ctx context.Context, userID string) (map[string]string, error) {
	rows, err := s.db.Query(ctx, "SELECT role_id, origin FROM identity_role_assignments "+
		"WHERE principal_type = 'user' AND principal_id = ?", userID)
	if err != nil {
		return nil, wrap("read roles", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var role, origin string
		if err := rows.Scan(&role, &origin); err != nil {
			return nil, wrap("read roles", err)
		}
		out[role] = origin
	}
	return out, wrap("read roles", rows.Err())
}

// HoldersOf counts the active people holding a role.
func (s *Store) HoldersOf(ctx context.Context, roleID string) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, "SELECT count(*) FROM identity_role_assignments a "+
		"JOIN identity_users u ON a.principal_type = 'user' AND u.id = a.principal_id "+
		"WHERE a.role_id = ? AND u.status = ?", roleID, api.StatusActive).Scan(&n)
	return n, wrap("count holders", err)
}

// Roles is the custom roles, by name.
func (s *Store) Roles(ctx context.Context) ([]api.Role, error) {
	rows, err := s.db.Query(ctx, "SELECT id, name, description, version FROM identity_roles ORDER BY name_key")
	if err != nil {
		return nil, wrap("list roles", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.Role{}
	for rows.Next() {
		var r api.Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Version); err != nil {
			return nil, wrap("list roles", err)
		}
		r.SRN = kernel.IdentitySRN(kernel.ResGroup, r.ID)
		out = append(out, r)
	}
	return out, wrap("list roles", rows.Err())
}

// CreateRole adds a custom role; ErrConflict when its id or name is taken.
func (s *Store) CreateRole(ctx context.Context, r api.Role, now time.Time) error {
	// capabilities is a retired column, kept empty.
	_, err := s.db.Exec(ctx, "INSERT INTO identity_roles (id, name, name_key, description, capabilities, "+
		"created_at, version) VALUES (?, ?, ?, ?, '', ?, 1)",
		r.ID, r.Name, strings.ToLower(r.Name), r.Description, ms(now))
	return wrap("create role", err)
}

// SaveRole changes a custom role if it is still at basedOn.
func (s *Store) SaveRole(ctx context.Context, r api.Role, basedOn int) error {
	res, err := s.db.Exec(ctx, "UPDATE identity_roles SET name = ?, name_key = ?, description = ?, "+
		"version = version + 1 WHERE id = ? AND version = ?",
		r.Name, strings.ToLower(r.Name), r.Description, r.ID, basedOn)
	return s.versioned(res, err, "save role")
}

// DeleteRole removes a custom role, and everyone's assignment of it.
func (s *Store) DeleteRole(ctx context.Context, id string, basedOn int) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		res, err := s.db.Exec(ctx, "DELETE FROM identity_roles WHERE id = ? AND version = ?", id, basedOn)
		if err := s.versioned(res, err, "delete role"); err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, "DELETE FROM identity_role_assignments WHERE role_id = ?", id)
		return wrap("delete role", err)
	})
}

func (s *Store) versioned(res sql.Result, err error, what string) error {
	if err != nil {
		return wrap(what, err)
	}
	n, err := affected(res)
	if err != nil {
		return err
	}
	if n == 0 {
		return api.ErrStale
	}
	return nil
}

// SessionRecord is a stored session.
type SessionRecord struct {
	Digest             string
	UserID             string
	CreatedAt, LastUse time.Time
}

// CreateSession stores a session.
func (s *Store) CreateSession(ctx context.Context, r SessionRecord) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_sessions (digest, user_id, created_at, last_used_at) "+
		"VALUES (?, ?, ?, ?)", r.Digest, r.UserID, ms(r.CreatedAt), ms(r.LastUse))
	return wrap("create session", err)
}

// Session is the session with digest.
func (s *Store) Session(ctx context.Context, digest string) (SessionRecord, error) {
	r := SessionRecord{Digest: digest}
	var created, used int64
	err := s.db.QueryRow(ctx, "SELECT user_id, created_at, last_used_at FROM identity_sessions WHERE digest = ?",
		digest).Scan(&r.UserID, &created, &used)
	r.CreatedAt, r.LastUse = time.UnixMilli(created).UTC(), time.UnixMilli(used).UTC()
	return r, wrap("read session", err)
}

// TouchSession records a session's use.
func (s *Store) TouchSession(ctx context.Context, digest string, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE identity_sessions SET last_used_at = ? WHERE digest = ?", ms(now), digest)
	return wrap("touch session", err)
}

// DeleteSession ends one session.
func (s *Store) DeleteSession(ctx context.Context, digest string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM identity_sessions WHERE digest = ?", digest)
	return wrap("end session", err)
}

// EndSessions ends every session of a person.
func (s *Store) EndSessions(ctx context.Context, userID string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM identity_sessions WHERE user_id = ?", userID)
	return wrap("end sessions", err)
}

// TokenRecord is a stored token.
type TokenRecord struct {
	api.Token
	Digest string
}

//nolint:gosec // column names, not a credential
const tokenColumns = "id, digest, kind, name, hint, owner_id, created_by, created_at, expires_at, last_used_at"

func scanToken(row interface{ Scan(...any) error }) (TokenRecord, error) {
	var (
		t             TokenRecord
		owner         sql.NullString
		created       int64
		expires, used sql.NullInt64
	)
	err := row.Scan(&t.ID, &t.Digest, &t.Kind, &t.Name, &t.Hint, &owner, &t.CreatedBy, &created, &expires, &used)
	t.OwnerID = owner.String
	t.CreatedAt = time.UnixMilli(created).UTC()
	t.ExpiresAt, t.LastUsedAt = fromMS(expires), fromMS(used)
	t.SRN = kernel.IdentitySRN(kernel.ResToken, t.ID)
	return t, err //nolint:wrapcheck // wrapped by the caller
}

// CreateToken stores a token.
func (s *Store) CreateToken(ctx context.Context, t TokenRecord) error {
	var owner any
	if t.OwnerID != "" {
		owner = t.OwnerID
	}
	// capabilities is a retired column, kept empty.
	_, err := s.db.Exec(ctx, "INSERT INTO identity_tokens ("+tokenColumns+", capabilities) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '')",
		t.ID, t.Digest, t.Kind, t.Name, t.Hint, owner, t.CreatedBy, ms(t.CreatedAt), nullMS(t.ExpiresAt))
	return wrap("create token", err)
}

// TokenByDigest is the token whose secret has digest.
func (s *Store) TokenByDigest(ctx context.Context, digest string) (TokenRecord, error) {
	t, err := scanToken(s.db.QueryRow(ctx, "SELECT "+tokenColumns+" FROM identity_tokens WHERE digest = ?", digest))
	return t, wrap("read token", err)
}

// Tokens lists tokens of a kind, newest first; ownerID narrows personal
// tokens to one person's.
func (s *Store) Tokens(ctx context.Context, kind api.TokenKind, ownerID string) ([]api.Token, error) {
	q, args := "SELECT "+tokenColumns+" FROM identity_tokens WHERE kind = ?", []any{kind}
	if ownerID != "" {
		q += " AND owner_id = ?"
		args = append(args, ownerID)
	}
	rows, err := s.db.Query(ctx, q+" ORDER BY created_at DESC, id", args...)
	if err != nil {
		return nil, wrap("list tokens", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.Token{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, wrap("list tokens", err)
		}
		out = append(out, t.Token)
	}
	return out, wrap("list tokens", rows.Err())
}

// DeleteToken revokes a token of a kind; ownerID, when set, must own it.
// ErrNotFound when there is no such token.
func (s *Store) DeleteToken(ctx context.Context, id string, kind api.TokenKind, ownerID string) error {
	q, args := "DELETE FROM identity_tokens WHERE id = ? AND kind = ?", []any{id, kind}
	if ownerID != "" {
		q += " AND owner_id = ?"
		args = append(args, ownerID)
	}
	res, err := s.db.Exec(ctx, q, args...)
	if err != nil {
		return wrap("revoke token", err)
	}
	n, err := affected(res)
	if err == nil && n == 0 {
		err = api.ErrNotFound
	}
	return err
}

// TouchToken records a token's use.
func (s *Store) TouchToken(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE identity_tokens SET last_used_at = ? WHERE id = ?", ms(now), id)
	return wrap("touch token", err)
}

// CodeRecord is a stored one-time code.
type CodeRecord struct {
	Digest    string
	Purpose   string
	UserID    string
	CreatedAt time.Time
	ExpiresAt *time.Time
}

// Code purposes.
const (
	CodeSetup  = "setup"
	CodeInvite = "invite"
	CodeReset  = "reset"
)

// ReplaceCodes stores a code in place of every other code with the same
// purpose for the same person (or, for setup, every setup code).
func (s *Store) ReplaceCodes(ctx context.Context, c CodeRecord) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		q, args := "DELETE FROM identity_codes WHERE purpose = ?", []any{c.Purpose}
		if c.UserID != "" {
			q += " AND user_id = ?"
			args = append(args, c.UserID)
		}
		if _, err := s.db.Exec(ctx, q, args...); err != nil {
			return wrap("store code", err)
		}
		var user any
		if c.UserID != "" {
			user = c.UserID
		}
		_, err := s.db.Exec(ctx, "INSERT INTO identity_codes (digest, purpose, user_id, created_at, expires_at) "+
			"VALUES (?, ?, ?, ?, ?)", c.Digest, c.Purpose, user, ms(c.CreatedAt), nullMS(c.ExpiresAt))
		return wrap("store code", err)
	})
}

// TakeCode removes and returns the code with digest, so it works once even
// when two requests race to use it. ErrNotFound when there is none.
func (s *Store) TakeCode(ctx context.Context, digest string) (CodeRecord, error) {
	c := CodeRecord{Digest: digest}
	var (
		user    sql.NullString
		created int64
		expires sql.NullInt64
	)
	err := s.db.QueryRow(ctx, "DELETE FROM identity_codes WHERE digest = ? "+
		"RETURNING purpose, user_id, created_at, expires_at", digest).Scan(&c.Purpose, &user, &created, &expires)
	c.UserID, c.CreatedAt, c.ExpiresAt = user.String, time.UnixMilli(created).UTC(), fromMS(expires)
	return c, wrap("use code", err)
}

// Settings are the sign-in settings, or ok false before any are saved.
func (s *Store) Settings(ctx context.Context) (api.Settings, bool, error) {
	var (
		out           api.Settings
		anon, local   int
		idle, longest int64
	)
	err := s.db.QueryRow(ctx, "SELECT anonymous_viewing, session_idle_ms, session_max_ms, local_sign_in, version "+
		"FROM identity_settings WHERE id = 1").Scan(&anon, &idle, &longest, &local, &out.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	out.AnonymousViewing, out.LocalSignIn = anon == 1, local == 1
	out.SessionIdle, out.SessionMax = time.Duration(idle)*time.Millisecond, time.Duration(longest)*time.Millisecond
	return out, err == nil, wrap("read settings", err)
}

// SaveSettings writes the settings if they are still at basedOn (0 for
// none saved yet) and returns the new version.
func (s *Store) SaveSettings(ctx context.Context, in api.Settings, basedOn int) (int, error) {
	anon, local := flag(in.AnonymousViewing), flag(in.LocalSignIn)
	idle, longest := in.SessionIdle.Milliseconds(), in.SessionMax.Milliseconds()
	if basedOn == 0 {
		_, err := s.db.Exec(ctx, "INSERT INTO identity_settings (id, anonymous_viewing, session_idle_ms, "+
			"session_max_ms, local_sign_in, version) VALUES (1, ?, ?, ?, ?, 1)", anon, idle, longest, local)
		if errors.Is(err, sqldb.ErrConflict) {
			return 0, api.ErrStale
		}
		return 1, wrap("save settings", err)
	}
	res, err := s.db.Exec(ctx, "UPDATE identity_settings SET anonymous_viewing = ?, session_idle_ms = ?, "+
		"session_max_ms = ?, local_sign_in = ?, version = version + 1 WHERE id = 1 AND version = ?",
		anon, idle, longest, local, basedOn)
	return basedOn + 1, s.versioned(res, err, "save settings")
}

// Audit records a change.
func (s *Store) Audit(ctx context.Context, e api.AuditEntry) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_audit (at, actor, action, target, detail) VALUES (?, ?, ?, ?, ?)",
		ms(e.At), e.Actor, e.Action, e.Target, e.Detail)
	return wrap("audit", err)
}

// AuditTrail is the latest limit changes, newest first.
func (s *Store) AuditTrail(ctx context.Context, limit int) ([]api.AuditEntry, error) {
	rows, err := s.db.Query(ctx, "SELECT at, actor, action, target, detail FROM identity_audit "+
		"ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, wrap("read audit", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.AuditEntry{}
	for rows.Next() {
		var e api.AuditEntry
		var at int64
		if err := rows.Scan(&at, &e.Actor, &e.Action, &e.Target, &e.Detail); err != nil {
			return nil, wrap("read audit", err)
		}
		e.At = time.UnixMilli(at).UTC()
		out = append(out, e)
	}
	return out, wrap("read audit", rows.Err())
}

// Expire deletes sessions idle or older than the settings allow, and
// expired tokens and codes.
func (s *Store) Expire(ctx context.Context, now time.Time, set api.Settings) error {
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{
			"DELETE FROM identity_sessions WHERE last_used_at < ? OR created_at < ?",
			[]any{ms(now.Add(-set.SessionIdle)), ms(now.Add(-set.SessionMax))},
		},
		{"DELETE FROM identity_tokens WHERE expires_at IS NOT NULL AND expires_at < ?", []any{ms(now)}},
		{"DELETE FROM identity_codes WHERE expires_at IS NOT NULL AND expires_at < ?", []any{ms(now)}},
		{"DELETE FROM identity_sso_attempts WHERE created_at < ?", []any{ms(now.Add(-time.Hour))}},
	} {
		if _, err := s.db.Exec(ctx, q.sql, q.args...); err != nil {
			return wrap("expire", err)
		}
	}
	return nil
}
