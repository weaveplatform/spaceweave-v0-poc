package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// NewAssignmentID is a fresh assignment id.
func NewAssignmentID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return "asg_" + hex.EncodeToString(b[:])
}

const assignmentColumns = "a.id, a.principal_type, a.principal_id, a.role_id, a.scope, a.valid_from, a.valid_until, " +
	"a.origin, a.created_by, a.created_at, " +
	"COALESCE(u.name, t.name, '')"

// The name joins: a person's or an application's name, for lists. A
// group's name is its id.
const assignmentFrom = " FROM identity_role_assignments a " +
	"LEFT JOIN identity_users u ON a.principal_type = 'user' AND u.id = a.principal_id " +
	"LEFT JOIN identity_tokens t ON a.principal_type = 'application' AND t.id = a.principal_id "

func scanAssignment(row interface{ Scan(...any) error }) (api.Assignment, error) {
	var (
		a           api.Assignment
		scope       string
		from, until sql.NullInt64
		created     int64
	)
	if err := row.Scan(&a.ID, &a.PrincipalType, &a.PrincipalID, &a.RoleID, &scope, &from, &until,
		&a.Origin, &a.CreatedBy, &created, &a.PrincipalName); err != nil {
		return a, err //nolint:wrapcheck // wrapped by the caller
	}
	a.Scope, _ = kernel.ParsePlace(scope) // written only by CreateAssignment and the org-wide helpers
	a.ValidFrom, a.ValidUntil = fromMS(from), fromMS(until)
	a.CreatedAt = time.UnixMilli(created).UTC()
	if a.PrincipalType == api.PrincipalGroup {
		a.PrincipalName = a.PrincipalID
	}
	return a, nil
}

// Assignments lists the assignments q matches, by principal then role.
func (s *Store) Assignments(ctx context.Context, q api.AssignmentQuery) ([]api.Assignment, error) {
	where, args := []string{"1 = 1"}, []any{}
	for _, f := range [...]struct{ col, v string }{
		{"a.principal_type", q.PrincipalType}, {"a.principal_id", q.PrincipalID}, {"a.role_id", q.RoleID},
	} {
		if f.v != "" {
			where = append(where, f.col+" = ?")
			args = append(args, f.v)
		}
	}
	return s.queryAssignments(ctx, " WHERE "+strings.Join(where, " AND ")+
		" ORDER BY a.principal_type, a.principal_id, a.role_id, a.scope", args...)
}

// Assignment is one assignment.
func (s *Store) Assignment(ctx context.Context, id string) (api.Assignment, error) {
	a, err := scanAssignment(s.db.QueryRow(ctx, "SELECT "+assignmentColumns+assignmentFrom+"WHERE a.id = ?", id))
	return a, wrap("read assignment", err)
}

// AssignmentsFor are the assignments a principal holds directly and through
// its groups.
func (s *Store) AssignmentsFor(ctx context.Context, principalType, principalID string, groups []string) ([]api.Assignment, error) {
	where := "(a.principal_type = ? AND a.principal_id = ?)"
	args := []any{principalType, principalID}
	if len(groups) > 0 {
		where += " OR (a.principal_type = 'group' AND a.principal_id IN (?" + strings.Repeat(", ?", len(groups)-1) + "))"
		for _, g := range groups {
			args = append(args, g)
		}
	}
	return s.queryAssignments(ctx, " WHERE "+where+" ORDER BY a.id", args...)
}

func (s *Store) queryAssignments(ctx context.Context, tail string, args ...any) ([]api.Assignment, error) {
	rows, err := s.db.Query(ctx, "SELECT "+assignmentColumns+assignmentFrom+tail, args...)
	if err != nil {
		return nil, wrap("list assignments", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.Assignment{}
	for rows.Next() {
		a, err := scanAssignment(rows)
		if err != nil {
			return nil, wrap("list assignments", err)
		}
		out = append(out, a)
	}
	return out, wrap("list assignments", rows.Err())
}

// CreateAssignment stores a; ErrConflict when the principal already holds
// the role at that scope.
func (s *Store) CreateAssignment(ctx context.Context, a api.Assignment) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_role_assignments (id, principal_type, principal_id, role_id, "+
		"scope, valid_from, valid_until, origin, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		a.ID, a.PrincipalType, a.PrincipalID, a.RoleID, a.Scope.String(), nullMS(a.ValidFrom), nullMS(a.ValidUntil),
		a.Origin, a.CreatedBy, ms(a.CreatedAt))
	return wrap("create assignment", err)
}

// DeleteAssignment removes one; ErrNotFound when it isn't there.
func (s *Store) DeleteAssignment(ctx context.Context, id string) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_role_assignments WHERE id = ?", id)
	if err != nil {
		return wrap("delete assignment", err)
	}
	n, err := affected(res)
	if err == nil && n == 0 {
		err = api.ErrNotFound
	}
	return err
}

// DeleteAssignmentsOf removes every assignment a principal holds directly.
func (s *Store) DeleteAssignmentsOf(ctx context.Context, principalType, principalID string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM identity_role_assignments WHERE principal_type = ? AND principal_id = ?",
		principalType, principalID)
	return wrap("delete assignments", err)
}

// GroupsOf are the groups a person was in at their last provider sign-in.
func (s *Store) GroupsOf(ctx context.Context, userID string) ([]string, error) {
	return s.strings(ctx, "SELECT group_name FROM identity_group_members WHERE user_id = ? ORDER BY group_name", userID)
}

// SetGroups records the groups a person is in now.
func (s *Store) SetGroups(ctx context.Context, userID string, groups []string) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "DELETE FROM identity_group_members WHERE user_id = ?", userID); err != nil {
			return wrap("set groups", err)
		}
		seen := map[string]bool{}
		for _, g := range groups {
			if g == "" || seen[g] {
				continue
			}
			seen[g] = true
			if _, err := s.db.Exec(ctx, "INSERT INTO identity_group_members (group_name, user_id) VALUES (?, ?)", g, userID); err != nil {
				return wrap("set groups", err)
			}
		}
		return nil
	})
}

// KnownGroups are the groups anyone is in, and those assignments name.
func (s *Store) KnownGroups(ctx context.Context) ([]string, error) {
	return s.strings(ctx, "SELECT group_name FROM identity_group_members UNION "+
		"SELECT principal_id FROM identity_role_assignments WHERE principal_type = 'group' ORDER BY 1")
}

func (s *Store) strings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, wrap("read groups", err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, wrap("read groups", err)
		}
		out = append(out, v)
	}
	return out, wrap("read groups", rows.Err())
}
