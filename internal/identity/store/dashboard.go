package store

import (
	"context"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// DashboardPeople reads the account fields needed by the projection. It never
// loads e-mail, memberships or credentials.
func (s *Store) DashboardPeople(ctx context.Context) ([]api.DashboardEntry, error) {
	rows, err := s.db.Query(ctx, "SELECT id, name, status FROM identity_users")
	if err != nil {
		return nil, wrap("read dashboard people", err)
	}
	defer func() { _ = rows.Close() }()
	var entries []api.DashboardEntry
	for rows.Next() {
		var entry api.DashboardEntry
		if err := rows.Scan(&entry.ID, &entry.Name, &entry.Status); err != nil {
			return nil, wrap("read dashboard person", err)
		}
		entries = append(entries, entry)
	}
	return entries, wrap("read dashboard people", rows.Err())
}
