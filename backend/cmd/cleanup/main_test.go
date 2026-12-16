package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Only db/smoke-init.sh supplies this disposable database. Never fall back to DATABASE_URL.
func TestCleanup(t *testing.T) {
	url := os.Getenv("CLEANUP_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("run make db-init-smoke with a disposable database")
	}
	ctx := t.Context()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// IDs 1–102 span two pages. IDs 103–105 are on the boundary, recent and active.
	exec(`INSERT INTO paper (uuid, owner_external_id, deleted_at)
		SELECT lpad(i::text,32,'0')::uuid, 'system',
		CASE WHEN i<=102 THEN $1::timestamptz - interval '1 day'
		WHEN i=103 THEN $1 WHEN i=104 THEN $1 + interval '1 day' END
		FROM generate_series(1,105) i`, cutoff)
	exec(`INSERT INTO stack (uuid,name,owner_external_id,deleted_at)
		SELECT uuid,uuid::text,'system',deleted_at FROM paper WHERE uuid >= '00000000-0000-0000-0000-000000000102';
		INSERT INTO stack_paper (uuid_stack,uuid_paper)
		SELECT s.uuid,p.uuid FROM stack s CROSS JOIN paper p;
		INSERT INTO metadata (uuid_paper) SELECT uuid FROM paper;
		WITH a AS (INSERT INTO author (name_last) VALUES ('Shared') RETURNING key)
		INSERT INTO paper_author (uuid_paper,key_author,position) SELECT uuid,a.key,1 FROM paper CROSS JOIN a`)

	calls := 0
	err = cleanup(ctx, db, cutoff, func(ctx context.Context, prefix string) error {
		calls++
		id := calls
		if calls > 1 {
			id++ // Paper 2 was restored after selection.
		}
		want := fmt.Sprintf("papers/00000000-0000-0000-0000-%012d/", id)
		if prefix != want {
			t.Fatalf("prefix %q, want %q", prefix, want)
		}
		if calls == 1 {
			// A concurrent restore must not be able to lock the paper being purged.
			var pgErr *pgconn.PgError
			_, err := db.Exec(ctx, "SELECT 1 FROM paper WHERE uuid='00000000-0000-0000-0000-000000000001' FOR UPDATE NOWAIT")
			if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
				t.Fatalf("expected a row lock during storage deletion, got %v", err)
			}
			// Restore the next candidate before its lock is acquired.
			exec("UPDATE paper SET deleted_at=NULL WHERE uuid='00000000-0000-0000-0000-000000000002'")
			return errors.New("partial storage failure")
		}
		return nil
	})
	if err == nil || calls != 101 {
		t.Fatalf("first pass: calls=%d err=%v", calls, err)
	}
	check := func(papers int) {
		t.Helper()
		for table, want := range map[string]int{"paper": papers, "paper_author": papers, "metadata": papers, "stack": 3, "stack_paper": 3 * papers, "author": 1} {
			var got int
			if err := db.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s count=%d, want %d", table, got, want)
			}
		}
	}
	check(5)
	retries := 0
	for range 2 {
		err := cleanup(ctx, db, cutoff, func(_ context.Context, prefix string) error {
			retries++
			if prefix != "papers/00000000-0000-0000-0000-000000000001/" {
				t.Fatalf("unexpected retry %q", prefix)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		check(4)
	}
	if retries != 1 {
		t.Fatalf("got %d retries, want 1", retries)
	}
}
