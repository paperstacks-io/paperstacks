package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
)

// ExpiredPaperIDs returns a bounded page in UUID order. An empty cursor starts the scan.
func (r *Repository) ExpiredPaperIDs(ctx context.Context, cutoff time.Time, after string) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		SELECT uuid::text FROM public.paper
		WHERE deleted_at < $1
		  AND ($2::text = '' OR uuid > NULLIF($2, '')::uuid)
		ORDER BY uuid LIMIT 100`, cutoff, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DeleteExpiredPaper rechecks eligibility under a row lock before touching storage.
// A failed transaction leaves the paper available for an idempotent retry.
func (r *Repository) DeleteExpiredPaper(ctx context.Context, id string, cutoff time.Time, store objectstorage.Store) (bool, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var lockedID string
	err = tx.QueryRow(ctx, `
		SELECT uuid::text FROM public.paper
		WHERE uuid = $1 AND deleted_at < $2 FOR UPDATE`, id, cutoff).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock paper: %w", err)
	}
	if err := store.DeletePrefix(ctx, "papers/"+lockedID+"/"); err != nil {
		return false, fmt.Errorf("delete paper objects: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM public.paper_author WHERE uuid_paper=$1", id); err != nil {
		return false, fmt.Errorf("delete paper authors: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM public.paper WHERE uuid=$1", id); err != nil {
		return false, fmt.Errorf("delete paper: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
