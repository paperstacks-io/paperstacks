package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
)

const selectPapers = `SELECT
	uuid::text,
	doi,
	title,
	title_short,
	publication_year,
	publication_month,
	publication_day,
	paper_type::text,
	publication_status::text,
	publication_status_timestamp,
	abstract,
	keywords,
	storage_key_pdf,
	storage_key_annotated_pdf,
	storage_key_fulltext_tei,
	p.created_at,
	p.updated_at,
	u.external_id, u.email, COALESCE(u.orcid, ''), u.created_at, u.updated_at
FROM public.paper p
JOIN public.app_user u ON u.external_id = p.owner_external_id
`

func scanPapers(rows pgx.Rows) ([]domain.Paper, error) {
	papers := make([]domain.Paper, 0)
	for rows.Next() {
		paper, err := scanPaper(rows)
		if err != nil {
			return nil, err
		}
		papers = append(papers, paper)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return papers, nil
}

func scanPaper(row pgx.Row) (domain.Paper, error) {
	var d paperDAO
	err := row.Scan(
		&d.UUID, &d.DOI, &d.Title, &d.TitleShort,
		&d.Year, &d.Month, &d.Day, &d.Type, &d.PublicationStatus,
		&d.StatusTimestamp, &d.Abstract, &d.Keywords, &d.StorageKeyPDF,
		&d.StorageKeyAnnotatedPDF, &d.StorageKeyFulltextTEI,
		&d.CreatedAt, &d.UpdatedAt,
		&d.Owner.ExternalID, &d.Owner.Email, &d.Owner.ORCID, &d.Owner.CreatedAt, &d.Owner.UpdatedAt,
	)
	if err != nil {
		return domain.Paper{}, err
	}
	return d.domain(), nil
}

func updatePaper(ctx context.Context, tx pgx.Tx, userID, uuid string, paper domain.Paper) error {
	args, err := paperArguments(uuid, paper)
	if err != nil {
		return fmt.Errorf("prepare paper update: %w", err)
	}
	result, err := tx.Exec(ctx, `
		UPDATE public.paper
		SET doi = $2,
			title = $3,
			title_short = $4,
			publication_year = $5,
			publication_month = $6,
			publication_day = $7,
			paper_type = $8,
			publication_status = $9,
			publication_status_timestamp = $10,
			abstract = $11,
			keywords = $12
		WHERE uuid = $1 AND owner_external_id = $13 AND deleted_at IS NULL`, append(args, userID)...)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "paper_owner_doi_uq" {
			return fmt.Errorf("update paper: %w: %w", domain.ErrPaperAlreadyExists, err)
		}
		return fmt.Errorf("update paper: %w", err)
	}
	changed := result.RowsAffected()
	if changed == 0 {
		return domain.ErrPaperNotFound
	}

	return nil
}

func insertPaper(ctx context.Context, tx pgx.Tx, paper *domain.Paper) error {
	args, err := paperArguments(paper.UUID, *paper)
	if err != nil {
		return err
	}
	args = append(args, nullString(paper.StorageKeyAnnotatedPDF), nullString(paper.StorageKeyFulltextTEI), paper.Owner.ExternalID)
	err = tx.QueryRow(ctx, `
		WITH inserted AS (
			INSERT INTO public.paper (
				uuid, doi, title, title_short, publication_year, publication_month, publication_day,
				paper_type, publication_status, publication_status_timestamp, abstract, keywords,
				storage_key_annotated_pdf, storage_key_fulltext_tei, owner_external_id
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING created_at, updated_at, owner_external_id
		)
		SELECT i.created_at, i.updated_at, u.email, COALESCE(u.orcid, ''), u.created_at, u.updated_at
		FROM inserted i JOIN public.app_user u ON u.external_id = i.owner_external_id`, args...).Scan(
		&paper.CreatedAt, &paper.UpdatedAt, &paper.Owner.Email, &paper.Owner.ORCID, &paper.Owner.CreatedAt, &paper.Owner.UpdatedAt)
	if err != nil {
		return err
	}
	paper.CreatedAt = paper.CreatedAt.UTC()
	paper.UpdatedAt = paper.UpdatedAt.UTC()
	return nil
}

func paperArguments(uuid string, paper domain.Paper) ([]any, error) {
	statusTimestamp, err := timestampValue(paper.PublicationStatusTimestamp)
	if err != nil {
		return nil, fmt.Errorf("parse publication status timestamp: %w", err)
	}

	return []any{
		uuid,
		nullString(paper.DOI),
		nullString(paper.Title),
		nullString(paper.TitleShort),
		nullInt(paper.PublicationDate.Year),
		nullInt(paper.PublicationDate.Month),
		nullInt(paper.PublicationDate.Day),
		nullString(string(paper.Type)),
		nullString(paper.PublicationStatus),
		statusTimestamp,
		nullString(paper.Abstract),
		paper.Keywords,
	}, nil
}
