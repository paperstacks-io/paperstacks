package postgres

import (
	"context"
	"fmt"
	"time"
)

// DeleteExpiredStacks also removes memberships via ON DELETE CASCADE.
func (r *Repository) DeleteExpiredStacks(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := r.db.Exec(ctx, "DELETE FROM public.stack WHERE deleted_at < $1", cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired stacks: %w", err)
	}
	return tag.RowsAffected(), nil
}
