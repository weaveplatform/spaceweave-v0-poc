package outbox

import (
	"context"
	"fmt"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

type AuditPosition struct {
	At time.Time
	ID string
}

// DashboardAudit is a separate newest-by-time index over the outbox. The
// existing event log and relay retain their sequence-based order.
func (s *Store) DashboardAudit(ctx context.Context, after AuditPosition, limit int) (events []kernel.Event, count int, more bool, err error) {
	if err := s.db.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&count); err != nil {
		return nil, 0, false, fmt.Errorf("count dashboard audit events: %w", err)
	}
	if limit == 0 {
		return nil, count, false, nil
	}
	query := "ORDER BY time DESC, id DESC LIMIT ?"
	args := []any{limit + 1}
	if after.ID != "" {
		query = "WHERE time < ? OR (time = ? AND id < ?) " + query
		args = []any{after.At.UnixMilli(), after.At.UnixMilli(), after.ID, limit + 1}
	}
	events, err = s.list(ctx, query, args...)
	if err != nil {
		return nil, 0, false, err
	}
	more = len(events) > limit
	return events[:min(len(events), limit)], count, more, nil
}
