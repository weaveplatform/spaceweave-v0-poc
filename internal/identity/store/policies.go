package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// PolicyRecord is a customer-managed policy as stored.
type PolicyRecord struct {
	ID             string
	Description    string
	Kind           kernel.PolicyKind
	DefaultVersion int
	NextVersion    int
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// VersionRecord is one version of a policy.
type VersionRecord struct {
	PolicyID  string
	Version   int
	Document  string
	CreatedBy string
	CreatedAt time.Time
}

const policyColumns = "id, description, kind, default_version, next_version, created_by, created_at, updated_at"

func scanPolicy(row interface{ Scan(...any) error }) (PolicyRecord, error) {
	var (
		p                PolicyRecord
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.Description, &p.Kind, &p.DefaultVersion, &p.NextVersion, &p.CreatedBy, &created, &updated)
	p.CreatedAt, p.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return p, err //nolint:wrapcheck // wrapped by the caller
}

// Policies is every customer-managed policy, by name.
func (s *Store) Policies(ctx context.Context) ([]PolicyRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT "+policyColumns+" FROM identity_policies ORDER BY name_key")
	if err != nil {
		return nil, wrap("list policies", err)
	}
	defer func() { _ = rows.Close() }()
	out := []PolicyRecord{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, wrap("list policies", err)
		}
		out = append(out, p)
	}
	return out, wrap("list policies", rows.Err())
}

// Policy is one customer-managed policy.
func (s *Store) Policy(ctx context.Context, id string) (PolicyRecord, error) {
	p, err := scanPolicy(s.db.QueryRow(ctx, "SELECT "+policyColumns+" FROM identity_policies WHERE id = ?", id))
	return p, wrap("policy", err)
}

// CreatePolicy adds a policy and its first version; ErrConflict when the
// name is taken, whatever its case.
func (s *Store) CreatePolicy(ctx context.Context, p PolicyRecord, document string) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		_, err := s.db.Exec(ctx, "INSERT INTO identity_policies (id, name_key, description, kind, default_version, "+
			"next_version, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, 1, 2, ?, ?, ?)",
			p.ID, strings.ToLower(p.ID), p.Description, p.Kind, p.CreatedBy, ms(p.CreatedAt), ms(p.CreatedAt))
		if err != nil {
			return wrap("create policy", err)
		}
		return s.addVersion(ctx, VersionRecord{PolicyID: p.ID, Version: 1, Document: document, CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt})
	})
}

func (s *Store) addVersion(ctx context.Context, v VersionRecord) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_policy_versions (policy_id, version, document, created_by, created_at) "+
		"VALUES (?, ?, ?, ?, ?)", v.PolicyID, v.Version, v.Document, v.CreatedBy, ms(v.CreatedAt))
	return wrap("add policy version", err)
}

// AddVersion stores the policy's next version, and makes it the default
// when asked.
func (s *Store) AddVersion(ctx context.Context, p PolicyRecord, v VersionRecord, setDefault bool) error {
	v.Version = p.NextVersion
	if err := s.addVersion(ctx, v); err != nil {
		return err
	}
	def := p.DefaultVersion
	if setDefault {
		def = v.Version
	}
	_, err := s.db.Exec(ctx, "UPDATE identity_policies SET next_version = ?, default_version = ?, updated_at = ? WHERE id = ?",
		p.NextVersion+1, def, ms(v.CreatedAt), p.ID)
	return wrap("add policy version", err)
}

// Versions are a policy's versions, newest first.
func (s *Store) Versions(ctx context.Context, id string) ([]VersionRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT policy_id, version, document, created_by, created_at FROM identity_policy_versions "+
		"WHERE policy_id = ? ORDER BY version DESC", id)
	if err != nil {
		return nil, wrap("list policy versions", err)
	}
	defer func() { _ = rows.Close() }()
	out := []VersionRecord{}
	for rows.Next() {
		var (
			v  VersionRecord
			at int64
		)
		if err := rows.Scan(&v.PolicyID, &v.Version, &v.Document, &v.CreatedBy, &at); err != nil {
			return nil, wrap("list policy versions", err)
		}
		v.CreatedAt = time.UnixMilli(at).UTC()
		out = append(out, v)
	}
	return out, wrap("list policy versions", rows.Err())
}

// DefaultDocuments is every customer-managed policy's default version's
// document, by policy id.
func (s *Store) DefaultDocuments(ctx context.Context) (map[string]VersionRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT v.policy_id, v.version, v.document FROM identity_policy_versions v "+
		"JOIN identity_policies p ON p.id = v.policy_id AND p.default_version = v.version")
	if err != nil {
		return nil, wrap("policy documents", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]VersionRecord{}
	for rows.Next() {
		var v VersionRecord
		if err := rows.Scan(&v.PolicyID, &v.Version, &v.Document); err != nil {
			return nil, wrap("policy documents", err)
		}
		out[v.PolicyID] = v
	}
	return out, wrap("policy documents", rows.Err())
}

// DeleteVersion removes one version; the module keeps the default.
func (s *Store) DeleteVersion(ctx context.Context, id string, version int, now time.Time) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_policy_versions WHERE policy_id = ? AND version = ?", id, version)
	if err := s.existed(res, err, "delete policy version"); err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, "UPDATE identity_policies SET updated_at = ? WHERE id = ?", ms(now), id)
	return wrap("delete policy version", err)
}

// SetDefault makes a stored version the default.
func (s *Store) SetDefault(ctx context.Context, id string, version int, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE identity_policies SET default_version = ?, updated_at = ? WHERE id = ?", version, ms(now), id)
	return wrap("set default version", err)
}

// DeletePolicy removes a policy and its versions.
func (s *Store) DeletePolicy(ctx context.Context, id string) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "DELETE FROM identity_policy_versions WHERE policy_id = ?", id); err != nil {
			return wrap("delete policy", err)
		}
		res, err := s.db.Exec(ctx, "DELETE FROM identity_policies WHERE id = ?", id)
		return s.existed(res, err, "delete policy")
	})
}

// Attachment is a managed policy attached to a principal.
type Attachment struct {
	Principal api.PrincipalRef
	PolicyID  string
}

func (s *Store) refs(ctx context.Context, what, query string, args ...any) ([]Attachment, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, wrap(what, err)
	}
	defer func() { _ = rows.Close() }()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.Principal.Type, &a.Principal.ID, &a.PolicyID); err != nil {
			return nil, wrap(what, err)
		}
		out = append(out, a)
	}
	return out, wrap(what, rows.Err())
}

// Attachments are every attachment, or those of the principals named.
func (s *Store) Attachments(ctx context.Context, of ...api.PrincipalRef) ([]Attachment, error) {
	q, args := principalFilter("SELECT principal_type, principal_id, policy_id FROM identity_policy_attachments", of)
	return s.refs(ctx, "list attachments", q+" ORDER BY principal_type, principal_id, policy_id", args...)
}

// Boundaries are every permissions boundary, or those of the principals named.
func (s *Store) Boundaries(ctx context.Context, of ...api.PrincipalRef) ([]Attachment, error) {
	q, args := principalFilter("SELECT principal_type, principal_id, policy_id FROM identity_boundaries", of)
	return s.refs(ctx, "list boundaries", q+" ORDER BY principal_type, principal_id", args...)
}

func principalFilter(q string, of []api.PrincipalRef) (string, []any) {
	if len(of) == 0 {
		return q, nil
	}
	conds := make([]string, len(of))
	args := make([]any, 0, 2*len(of))
	for i, p := range of {
		conds[i] = "(principal_type = ? AND principal_id = ?)"
		args = append(args, p.Type, p.ID)
	}
	return q + " WHERE " + strings.Join(conds, " OR "), args
}

// Attach attaches a policy; attaching it again changes nothing.
func (s *Store) Attach(ctx context.Context, a Attachment, now time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_policy_attachments (principal_type, principal_id, policy_id, attached_at) "+
		"VALUES (?, ?, ?, ?) ON CONFLICT (principal_type, principal_id, policy_id) DO NOTHING",
		a.Principal.Type, a.Principal.ID, a.PolicyID, ms(now))
	return wrap("attach policy", err)
}

// Detach detaches a policy; ErrNotFound when it wasn't attached.
func (s *Store) Detach(ctx context.Context, a Attachment) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_policy_attachments WHERE principal_type = ? AND principal_id = ? AND policy_id = ?",
		a.Principal.Type, a.Principal.ID, a.PolicyID)
	return s.existed(res, err, "detach policy")
}

// SetBoundary sets a principal's permissions boundary.
func (s *Store) SetBoundary(ctx context.Context, a Attachment, now time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_boundaries (principal_type, principal_id, policy_id, set_at) VALUES (?, ?, ?, ?) "+
		"ON CONFLICT (principal_type, principal_id) DO UPDATE SET policy_id = excluded.policy_id, set_at = excluded.set_at",
		a.Principal.Type, a.Principal.ID, a.PolicyID, ms(now))
	return wrap("set boundary", err)
}

// DeleteBoundary removes a principal's boundary; ErrNotFound when it had none.
func (s *Store) DeleteBoundary(ctx context.Context, p api.PrincipalRef) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_boundaries WHERE principal_type = ? AND principal_id = ?", p.Type, p.ID)
	return s.existed(res, err, "delete boundary")
}

// InlineRecord is an inline policy as stored.
type InlineRecord struct {
	Principal api.PrincipalRef
	Name      string
	Document  string
	UpdatedAt time.Time
}

// Inline are the inline policies of the principals named.
func (s *Store) Inline(ctx context.Context, of ...api.PrincipalRef) ([]InlineRecord, error) {
	q, args := principalFilter("SELECT principal_type, principal_id, name, document, updated_at FROM identity_inline_policies", of)
	rows, err := s.db.Query(ctx, q+" ORDER BY principal_type, principal_id, name", args...)
	if err != nil {
		return nil, wrap("list inline policies", err)
	}
	defer func() { _ = rows.Close() }()
	out := []InlineRecord{}
	for rows.Next() {
		var (
			r  InlineRecord
			at int64
		)
		if err := rows.Scan(&r.Principal.Type, &r.Principal.ID, &r.Name, &r.Document, &at); err != nil {
			return nil, wrap("list inline policies", err)
		}
		r.UpdatedAt = time.UnixMilli(at).UTC()
		out = append(out, r)
	}
	return out, wrap("list inline policies", rows.Err())
}

// PutInline adds or replaces an inline policy.
func (s *Store) PutInline(ctx context.Context, r InlineRecord) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_inline_policies (principal_type, principal_id, name, document, updated_at) "+
		"VALUES (?, ?, ?, ?, ?) ON CONFLICT (principal_type, principal_id, name) DO UPDATE SET "+
		"document = excluded.document, updated_at = excluded.updated_at",
		r.Principal.Type, r.Principal.ID, r.Name, r.Document, ms(r.UpdatedAt))
	return wrap("put inline policy", err)
}

// DeleteInline removes an inline policy; ErrNotFound when there is none.
func (s *Store) DeleteInline(ctx context.Context, p api.PrincipalRef, name string) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_inline_policies WHERE principal_type = ? AND principal_id = ? AND name = ?",
		p.Type, p.ID, name)
	return s.existed(res, err, "delete inline policy")
}

// ForgetPrincipal removes everything held by a principal that is gone.
func (s *Store) ForgetPrincipal(ctx context.Context, p api.PrincipalRef) error {
	for _, table := range []string{"identity_policy_attachments", "identity_inline_policies", "identity_boundaries", "identity_last_accessed"} {
		if _, err := s.db.Exec(ctx, "DELETE FROM "+table+" WHERE principal_type = ? AND principal_id = ?", p.Type, p.ID); err != nil {
			return wrap("forget principal", err)
		}
	}
	return nil
}

// GuardrailRecord is a guardrail attachment as stored.
type GuardrailRecord struct {
	PolicyID   string
	Target     kernel.SRN
	AttachedAt time.Time
}

// Guardrails are every guardrail attachment.
func (s *Store) Guardrails(ctx context.Context) ([]GuardrailRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT policy_id, target, attached_at FROM identity_guardrails ORDER BY target, policy_id")
	if err != nil {
		return nil, wrap("list guardrails", err)
	}
	defer func() { _ = rows.Close() }()
	out := []GuardrailRecord{}
	for rows.Next() {
		var (
			g  GuardrailRecord
			at int64
		)
		if err := rows.Scan(&g.PolicyID, &g.Target, &at); err != nil {
			return nil, wrap("list guardrails", err)
		}
		g.AttachedAt = time.UnixMilli(at).UTC()
		out = append(out, g)
	}
	return out, wrap("list guardrails", rows.Err())
}

// AttachGuardrail attaches a guardrail; again changes nothing.
func (s *Store) AttachGuardrail(ctx context.Context, g GuardrailRecord) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_guardrails (policy_id, target, attached_at) VALUES (?, ?, ?) "+
		"ON CONFLICT (policy_id, target) DO NOTHING", g.PolicyID, g.Target, ms(g.AttachedAt))
	return wrap("attach guardrail", err)
}

// DetachGuardrail detaches one; ErrNotFound when it wasn't attached.
func (s *Store) DetachGuardrail(ctx context.Context, policyID string, target kernel.SRN) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_guardrails WHERE policy_id = ? AND target = ?", policyID, target)
	return s.existed(res, err, "detach guardrail")
}

// TouchAccess records that p had a request for action allowed at at.
func (s *Store) TouchAccess(ctx context.Context, p api.PrincipalRef, action kernel.Action, at time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_last_accessed (principal_type, principal_id, action, at) VALUES (?, ?, ?, ?) "+
		"ON CONFLICT (principal_type, principal_id, action) DO UPDATE SET at = excluded.at",
		p.Type, p.ID, action, ms(at))
	return wrap("record access", err)
}

// LastAccessed is when p last had each action allowed, newest first.
func (s *Store) LastAccessed(ctx context.Context, p api.PrincipalRef) ([]api.LastAccess, error) {
	rows, err := s.db.Query(ctx, "SELECT action, at FROM identity_last_accessed WHERE principal_type = ? AND principal_id = ? "+
		"ORDER BY at DESC, action", p.Type, p.ID)
	if err != nil {
		return nil, wrap("last accessed", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.LastAccess{}
	for rows.Next() {
		var (
			a  api.LastAccess
			at int64
		)
		if err := rows.Scan(&a.Action, &at); err != nil {
			return nil, wrap("last accessed", err)
		}
		a.Service, a.At = a.Action.Service(), time.UnixMilli(at).UTC()
		out = append(out, a)
	}
	return out, wrap("last accessed", rows.Err())
}

// existed is ErrNotFound when a delete found nothing to delete.
func (s *Store) existed(res sql.Result, err error, what string) error {
	if err != nil {
		return wrap(what, err)
	}
	n, err := affected(res)
	if err == nil && n == 0 {
		return api.ErrNotFound
	}
	return err
}
