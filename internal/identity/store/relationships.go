package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

const tupleColumns = "object_type, object_id, relation, subject_type, subject_id, subject_relation, " +
	"valid_until, origin, created_by, created_at"

type tupleKey struct{ objType, objID, rel, subType, subID, subRel string }

func keyOf(t api.Tuple) tupleKey {
	ot, oid, _ := core.Object(t.Object)
	st, sid, srel, _ := core.Subject(t.Subject)
	return tupleKey{ot, oid, t.Relation, st, sid, srel}
}

// Tuples is every relationship, ended or not: the authorizer reads them
// all at once so a request sees one consistent state.
func (s *Store) Tuples(ctx context.Context) ([]api.Tuple, error) {
	rows, err := s.db.Query(ctx, "SELECT "+tupleColumns+" FROM identity_relationships "+
		"ORDER BY object_type, object_id, relation, subject_type, subject_id, subject_relation")
	if err != nil {
		return nil, wrap("read relationships", err)
	}
	defer func() { _ = rows.Close() }()
	out := []api.Tuple{}
	for rows.Next() {
		var (
			k       tupleKey
			until   sql.NullInt64
			t       api.Tuple
			created int64
		)
		if err := rows.Scan(&k.objType, &k.objID, &t.Relation, &k.subType, &k.subID, &k.subRel,
			&until, &t.Origin, &t.CreatedBy, &created); err != nil {
			return nil, wrap("read relationships", err)
		}
		t.Object = k.objType + ":" + k.objID
		t.Subject = k.subType + ":" + k.subID
		if k.subRel != "" {
			t.Subject += "#" + k.subRel
		}
		t.ValidUntil = fromMS(until)
		t.CreatedAt = time.UnixMilli(created).UTC()
		out = append(out, t)
	}
	return out, wrap("read relationships", rows.Err())
}

// WriteTuple adds a relationship; ErrConflict when it is already there.
func (s *Store) WriteTuple(ctx context.Context, t api.Tuple) error {
	k := keyOf(t)
	_, err := s.db.Exec(ctx, "INSERT INTO identity_relationships ("+tupleColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		k.objType, k.objID, k.rel, k.subType, k.subID, k.subRel, nullMS(t.ValidUntil), t.Origin, t.CreatedBy, ms(t.CreatedAt))
	return wrap("write relationship", err)
}

// DeleteTuple removes a relationship; ErrNotFound when there was none.
func (s *Store) DeleteTuple(ctx context.Context, t api.Tuple) error {
	k := keyOf(t)
	res, err := s.db.Exec(ctx, "DELETE FROM identity_relationships WHERE object_type = ? AND object_id = ? "+
		"AND relation = ? AND subject_type = ? AND subject_id = ? AND subject_relation = ?",
		k.objType, k.objID, k.rel, k.subType, k.subID, k.subRel)
	if err != nil {
		return wrap("remove relationship", err)
	}
	if n, err := affected(res); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return api.ErrNotFound
	}
	return nil
}

// DeleteObject removes every relationship of an object, and every one that
// names it as a subject.
func (s *Store) DeleteObject(ctx context.Context, object string) error {
	typ, id, _ := core.Object(object)
	_, err := s.db.Exec(ctx, "DELETE FROM identity_relationships WHERE (object_type = ? AND object_id = ?) "+
		"OR (subject_type = ? AND subject_id = ?)", typ, id, typ, id)
	return wrap("remove relationships", err)
}

// ReplaceParents makes the system's parent relationships exactly parents.
func (s *Store) ReplaceParents(ctx context.Context, parents []api.Tuple, now time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "DELETE FROM identity_relationships WHERE relation = ? AND origin = ?",
			api.RelParent, api.OriginSystem); err != nil {
			return wrap("replace parents", err)
		}
		for _, t := range parents {
			t.Origin, t.CreatedBy, t.CreatedAt = api.OriginSystem, api.OriginSystem, now
			if err := s.WriteTuple(ctx, t); err != nil {
				return err
			}
		}
		return nil
	})
}

// SyncGroups makes the groups single sign-on puts userID in exactly groups,
// leaving memberships an administrator gave alone. It reports whether any
// changed.
func (s *Store) SyncGroups(ctx context.Context, userID string, groups []string, now time.Time) (bool, error) {
	changed := false
	err := s.Tx(ctx, func(ctx context.Context) error {
		all, err := s.Tuples(ctx)
		if err != nil {
			return err
		}
		subject := api.TypeUser + ":" + userID
		held := map[string]string{}
		for _, t := range all {
			if t.Relation == api.RelMember && t.Subject == subject && strings.HasPrefix(t.Object, api.TypeGroup+":") {
				held[strings.TrimPrefix(t.Object, api.TypeGroup+":")] = t.Origin
			}
		}
		for g, origin := range held {
			if origin == api.OriginIdP && !slices.Contains(groups, g) {
				if err := s.DeleteTuple(ctx, api.Tuple{Object: api.TypeGroup + ":" + g, Relation: api.RelMember, Subject: subject}); err != nil {
					return err
				}
				changed = true
			}
		}
		for _, g := range groups {
			if _, ok := held[g]; ok {
				continue
			}
			t := api.Tuple{
				Object: api.TypeGroup + ":" + g, Relation: api.RelMember, Subject: subject,
				Origin: api.OriginIdP, CreatedBy: "sso", CreatedAt: now,
			}
			if err := s.WriteTuple(ctx, t); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	return changed, err
}
