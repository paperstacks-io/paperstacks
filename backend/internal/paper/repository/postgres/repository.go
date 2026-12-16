// Package postgres persists papers and their bibliographic data in PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
)

// Repository persists papers in PostgreSQL through native pgx.
type Repository struct {
	db *pgxpool.Pool
}

var _ domain.Repository = (*Repository)(nil)

// NewRepository shares the application's connection pool. Its owner closes it.
func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetByUUID(ctx context.Context, uuid string) (domain.Paper, error) {
	paper, err := scanPaper(r.db.QueryRow(ctx, selectPapers+` WHERE uuid = $1 AND deleted_at IS NULL`, uuid))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Paper{}, domain.ErrPaperNotFound
	}
	if err != nil {
		return domain.Paper{}, fmt.Errorf("get paper by UUID: %w", err)
	}

	papers := []domain.Paper{paper}
	if err := r.hydrate(ctx, papers); err != nil {
		return domain.Paper{}, fmt.Errorf("load paper by UUID: %w", err)
	}

	return papers[0], nil
}

// GetByUUIDs loads active papers and their bibliographic data in batches.
func (r *Repository) GetByUUIDs(ctx context.Context, uuids []string) ([]domain.Paper, error) {
	if len(uuids) == 0 {
		return []domain.Paper{}, nil
	}
	rows, err := r.db.Query(ctx, selectPapers+` WHERE uuid = ANY($1::uuid[]) AND deleted_at IS NULL`, uuids)
	if err != nil {
		return nil, fmt.Errorf("get papers by UUIDs: %w", err)
	}
	papers, err := scanPapers(rows)
	rows.Close() // Release the connection before loading bibliographic data.
	if err != nil {
		return nil, fmt.Errorf("scan papers by UUIDs: %w", err)
	}
	if err := r.hydrate(ctx, papers); err != nil {
		return nil, fmt.Errorf("load papers by UUIDs: %w", err)
	}
	return papers, nil
}

func (r *Repository) GetByDOI(ctx context.Context, userID string, doi string) (domain.Paper, error) {
	paper, err := scanPaper(r.db.QueryRow(ctx, selectPapers+` WHERE doi = $1 AND owner_external_id = $2 AND deleted_at IS NULL`, doi, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Paper{}, domain.ErrPaperNotFound
	}
	if err != nil {
		return domain.Paper{}, fmt.Errorf("get paper by DOI: %w", err)
	}

	papers := []domain.Paper{paper}
	if err := r.hydrate(ctx, papers); err != nil {
		return domain.Paper{}, fmt.Errorf("load paper by DOI: %w", err)
	}

	return papers[0], nil
}

func (r *Repository) List(ctx context.Context) ([]domain.Paper, error) {
	rows, err := r.db.Query(ctx, selectPapers+` WHERE deleted_at IS NULL ORDER BY uuid ASC`)
	if err != nil {
		return nil, fmt.Errorf("list papers: %w", err)
	}
	defer rows.Close()

	papers, err := scanPapers(rows)
	if err != nil {
		return nil, fmt.Errorf("list papers: %w", err)
	}
	if err := r.hydrate(ctx, papers); err != nil {
		return nil, fmt.Errorf("load listed papers: %w", err)
	}

	return papers, nil
}

func (r *Repository) Search(ctx context.Context, opts domain.SearchOptions) (domain.SearchResult, error) {
	if opts.SortBy != "" && opts.SortBy != "title" && opts.SortBy != "year" {
		return domain.SearchResult{}, domain.ErrInvalidSearch
	}
	query := strings.ToLower(opts.Query)

	const match = `
		deleted_at IS NULL AND ($1 = ''
			OR strpos(lower(title), $1) > 0
			OR EXISTS (
				SELECT 1
				FROM unnest(COALESCE(keywords, ARRAY[]::text[])) AS keyword(value)
				WHERE strpos(lower(keyword.value), $1) > 0
			)
		)`

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM public.paper WHERE `+match, query).Scan(&total); err != nil {
		return domain.SearchResult{}, fmt.Errorf("count papers: %w", err)
	}

	page := max(1, opts.Page)
	pageSize := opts.PageSize
	if pageSize < 1 {
		pageSize = max(1, total)
	}
	// Clamp pages before multiplication to avoid overflowing on untrusted input.
	offset := total
	if page-1 <= total/pageSize {
		offset = (page - 1) * pageSize
	}

	orderBy := "uuid ASC"
	switch opts.SortBy {
	case "title":
		if opts.Desc {
			orderBy = "title DESC, doi ASC, uuid ASC"
		} else {
			orderBy = "title ASC, doi ASC, uuid ASC"
		}
	case "year":
		if opts.Desc {
			orderBy = "publication_year DESC NULLS LAST, publication_month DESC NULLS LAST, publication_day DESC NULLS LAST, doi ASC, uuid ASC"
		} else {
			orderBy = "publication_year ASC NULLS FIRST, publication_month ASC NULLS FIRST, publication_day ASC NULLS FIRST, doi ASC, uuid ASC"
		}
	}

	rows, err := r.db.Query(ctx, selectPapers+` WHERE `+match+` ORDER BY `+orderBy+` LIMIT $2 OFFSET $3`, query, pageSize, offset)
	if err != nil {
		return domain.SearchResult{}, fmt.Errorf("search papers: %w", err)
	}
	defer rows.Close()

	papers, err := scanPapers(rows)
	if err != nil {
		return domain.SearchResult{}, fmt.Errorf("search papers: %w", err)
	}
	if err := r.hydrate(ctx, papers); err != nil {
		return domain.SearchResult{}, fmt.Errorf("load searched papers: %w", err)
	}

	return domain.SearchResult{
		Items:    papers,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		HasNext:  len(papers) < total-offset,
	}, nil
}

func (r *Repository) Save(ctx context.Context, paper domain.Paper) (domain.Paper, error) {
	if strings.TrimSpace(paper.Owner.ExternalID) == "" {
		return domain.Paper{}, domain.ErrInvalidPaper
	}
	paper = paper.Normalize()
	paper.StorageKeyPDF = ""

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return domain.Paper{}, fmt.Errorf("begin save paper: %w", err)
	}
	defer tx.Rollback(context.Background())

	if err := insertPaper(ctx, tx, &paper); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch pgErr.ConstraintName {
			case "paper_pk", "paper_owner_doi_uq":
				return domain.Paper{}, fmt.Errorf("save paper: %w: %w", domain.ErrPaperAlreadyExists, err)
			}
		}
		return domain.Paper{}, fmt.Errorf("save paper: %w", err)
	}
	if err := insertChildren(ctx, tx, paper); err != nil {
		return domain.Paper{}, fmt.Errorf("save paper: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Paper{}, fmt.Errorf("commit saved paper: %w", err)
	}

	return paper, nil
}

func (r *Repository) Update(ctx context.Context, userID string, uuid string, paper domain.Paper) error {
	if paper.UUID != "" && paper.UUID != uuid {
		return domain.ErrUUIDMismatch
	}
	paper.UUID = uuid
	paper = paper.Normalize()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin update paper: %w", err)
	}
	defer tx.Rollback(context.Background())

	if err := updatePaper(ctx, tx, userID, uuid, paper); err != nil {
		return err
	}

	if err := removePaperAuthors(ctx, tx, uuid); err != nil {
		return fmt.Errorf("replace paper authors: %w", err)
	}
	if err := insertChildren(ctx, tx, paper); err != nil {
		return fmt.Errorf("replace paper children: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit updated paper: %w", err)
	}

	return nil
}

func (r *Repository) AttachPDF(ctx context.Context, userID string, uuid string, storageKey string) error {
	result, err := r.db.Exec(ctx, `UPDATE public.paper SET storage_key_pdf = $2 WHERE uuid = $1 AND owner_external_id = $3 AND deleted_at IS NULL`, uuid, storageKey, userID)
	if err != nil {
		return fmt.Errorf("update paper attach PDF storage key: %w", err)
	}
	changed := result.RowsAffected()
	if changed == 0 {
		return domain.ErrPaperNotFound
	}
	return nil
}

func (r *Repository) AttachAnnotatedPDF(ctx context.Context, userID string, uuid string, storageKey string) error {
	result, err := r.db.Exec(ctx, `UPDATE public.paper SET storage_key_annotated_pdf = $2 WHERE uuid = $1 AND owner_external_id = $3 AND deleted_at IS NULL`, uuid, nullString(storageKey), userID)
	if err != nil {
		return fmt.Errorf("update paper attach annotated PDF storage key: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrPaperNotFound
	}
	return nil
}

func (r *Repository) AttachFulltextTEI(ctx context.Context, userID string, uuid string, storageKey string) error {
	result, err := r.db.Exec(ctx, `UPDATE public.paper SET storage_key_fulltext_tei = $2 WHERE uuid = $1 AND owner_external_id = $3 AND deleted_at IS NULL`, uuid, nullString(storageKey), userID)
	if err != nil {
		return fmt.Errorf("update paper attach fulltext TEI storage key: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrPaperNotFound
	}
	return nil
}

func (r *Repository) DetachPDF(ctx context.Context, userID string, uuid string) error {
	return r.AttachPDF(ctx, userID, uuid, "")
}

func (r *Repository) DetachAnnotatedPDF(ctx context.Context, userID string, uuid string) error {
	return r.AttachAnnotatedPDF(ctx, userID, uuid, "")
}

func (r *Repository) DetachFulltextTEI(ctx context.Context, userID string, uuid string) error {
	return r.AttachFulltextTEI(ctx, userID, uuid, "")
}

// Delete marks an active paper as deleted; the database retention job purges it later.
func (r *Repository) Delete(ctx context.Context, userID string, uuid string) error {
	result, err := r.db.Exec(ctx, `
		UPDATE public.paper
		SET deleted_at = statement_timestamp()
		WHERE uuid = $1 AND owner_external_id = $2 AND deleted_at IS NULL`, uuid, userID)
	if err != nil {
		return fmt.Errorf("soft delete paper: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.ErrPaperNotFound
	}
	return nil
}

func (r *Repository) hydrate(ctx context.Context, papers []domain.Paper) error {
	if len(papers) == 0 {
		return nil
	}

	byUUID := make(map[string]*domain.Paper, len(papers))
	uuids := make([]string, len(papers))
	for i := range papers {
		byUUID[papers[i].UUID] = &papers[i]
		uuids[i] = papers[i].UUID
	}

	if err := loadMetadata(ctx, r.db, byUUID, uuids); err != nil {
		return fmt.Errorf("load metadata: %w", err)
	}
	if err := loadAuthors(ctx, r.db, byUUID, uuids); err != nil {
		return fmt.Errorf("load authors: %w", err)
	}
	return nil
}

func insertChildren(ctx context.Context, tx pgx.Tx, paper domain.Paper) error {
	if err := upsertMetadata(ctx, tx, paper.UUID, paper.Metadata); err != nil {
		return fmt.Errorf("upsert metadata: %w", err)
	}
	if err := insertAuthors(ctx, tx, paper.UUID, paper.Authors); err != nil {
		return fmt.Errorf("insert authors: %w", err)
	}
	return nil
}
