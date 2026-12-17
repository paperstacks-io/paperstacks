// Command cleanup permanently removes papers and stacks soft-deleted over 30 days ago.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/joho/godotenv/autoload"
	"github.com/paperstacks.io/paperstacks/internal/common/config"
	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	papers "github.com/paperstacks.io/paperstacks/internal/paper/repository/postgres"
	stacks "github.com/paperstacks.io/paperstacks/internal/stack/repository/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		slog.Error("cleanup failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg := config.New()
	dbConfig, err := cfg.DatabasePoolConfig()
	if err != nil {
		return err
	}
	db, err := pgxpool.NewWithConfig(ctx, dbConfig)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := objectstorage.NewS3Store(cfg.ObjectStorage, slog.Default())
	if err != nil {
		return err
	}

	deletedBefore := time.Now().AddDate(0, 0, -30)
	return cleanup(ctx, db, deletedBefore, store)
}

func cleanup(ctx context.Context, db *pgxpool.Pool, deletedBefore time.Time, store objectstorage.Store) error {
	repo := papers.NewRepository(db)
	var deleted, failed int
	var after string
	var paperErr error
	for {
		ids, err := repo.ExpiredPaperIDs(ctx, deletedBefore, after)
		if err != nil {
			paperErr = fmt.Errorf("list expired papers: %w", err)
			break
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Advance even on failure. Retry failed papers on the next run.
			after = id
			paperCtx, cancel := context.WithTimeout(ctx, time.Minute)
			removed, err := repo.DeleteExpiredPaper(paperCtx, id, deletedBefore, store)
			cancel()
			if err != nil {
				failed++
				slog.Error("paper cleanup failed", "uuid", id, "error", err)
			} else if removed {
				deleted++
			}
		}
	}
	if failed > 0 {
		paperErr = errors.Join(paperErr, fmt.Errorf("%d paper deletions failed", failed))
	}
	count, stackErr := stacks.NewRepository(db).DeleteExpiredStacks(ctx, deletedBefore)
	slog.Info("cleanup finished", "cutoff", deletedBefore, "papers_deleted", deleted, "papers_failed", failed, "stacks_deleted", count)
	return errors.Join(paperErr, stackErr)
}
