package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// DashboardView returns version zero when the person has never saved or reset.
func (s *Store) DashboardView(ctx context.Context, person string) (int, []byte, error) {
	var version int
	var layout sql.NullString
	err := s.db.QueryRow(ctx, "SELECT version, layout FROM identity_dashboard_views WHERE person_id = ?", person).
		Scan(&version, &layout)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, wrap("read personal dashboard view", err)
	}
	if !layout.Valid {
		return version, nil, nil
	}
	return version, []byte(layout.String), nil
}

// SaveDashboardView compares the generation in the write itself. A reset
// stores NULL in the same row so a stale version cannot become current again.
func (s *Store) SaveDashboardView(ctx context.Context, person string, basedOn int, layout []byte) (int, error) {
	var encoded any
	if layout != nil {
		encoded = string(layout)
	}
	query := "UPDATE identity_dashboard_views SET version = version + 1, layout = ? WHERE person_id = ? AND version = ? RETURNING version"
	args := []any{encoded, person, basedOn}
	if basedOn == 0 {
		query = "INSERT INTO identity_dashboard_views (layout, person_id, version) VALUES (?, ?, 1) ON CONFLICT (person_id) DO NOTHING RETURNING version"
		args = args[:2]
	}
	var version int
	err := s.db.QueryRow(ctx, query, args...).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, api.ErrStale
	}
	return version, wrap("save personal dashboard view", err)
}
