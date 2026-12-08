package sdk

import (
	"context"
	"iter"
)

// Pages walks a cursor-paginated list lazily, starting at cursor (nil for
// the first page). fetch reads one page: its items and the next cursor,
// nil or empty on the last. Iteration stops when the caller breaks, at the
// first error, or with ErrPagination when the server repeats a cursor,
// which would otherwise loop for ever.
func Pages[T any](
	ctx context.Context,
	cursor *string,
	fetch func(ctx context.Context, cursor *string) ([]T, *string, error),
) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		at, seen := cursor, map[string]bool{}
		if at != nil {
			seen[*at] = true
		}
		for {
			items, next, err := fetch(ctx, at)
			if err != nil {
				yield(zero, err)
				return
			}
			for _, item := range items {
				if !yield(item, nil) {
					return
				}
			}
			if next == nil || *next == "" {
				return
			}
			if seen[*next] {
				yield(zero, ErrPagination)
				return
			}
			seen[*next] = true
			at = next
		}
	}
}
