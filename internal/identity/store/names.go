package store

import "context"

// Names are what each person, group, token and sign-in provider is called
// now, keyed kind/id: what the audit log shows in place of the ids its
// events keep. A person is named by their name, or their email without one.
func (s *Store) Names(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, q := range []struct{ kind, query string }{
		{"user", "SELECT id, CASE WHEN name = '' THEN email ELSE name END FROM identity_users"},
		{"group", "SELECT id, name FROM identity_roles"},
		{"token", "SELECT id, name FROM identity_tokens"},
		{"identity-provider", "SELECT id, name FROM identity_providers"},
	} {
		if err := s.names(ctx, q.kind, q.query, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) names(ctx context.Context, kind, query string, into map[string]string) error {
	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return wrap("read names", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return wrap("read names", err)
		}
		into[kind+"/"+id] = name
	}
	return wrap("read names", rows.Err())
}
