package sdk

import (
	"context"
	"fmt"
	"iter"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// Events walks the audit log, newest first, from params' cursor.
func (c *Client) Events(ctx context.Context, params *operator.ListEventsParams) iter.Seq2[operator.EventItem, error] {
	var query operator.ListEventsParams
	if params != nil {
		query = *params
	}
	return Pages(ctx, query.Cursor, func(ctx context.Context, cursor *string) ([]operator.EventItem, *string, error) {
		page := query
		page.Cursor = cursor
		r, err := c.Operator.ListEventsWithResponse(ctx, &page)
		if err != nil {
			return nil, nil, fmt.Errorf("list events: %w", err)
		}
		if err := Check(r.HTTPResponse, r.Body); err != nil {
			return nil, nil, err
		}
		if r.JSON200 == nil {
			return nil, nil, fmt.Errorf("list events: %w", ErrNoResponse)
		}
		return r.JSON200.Events, r.JSON200.Next, nil
	})
}
