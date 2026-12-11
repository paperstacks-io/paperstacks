// Package application provides paper application services.
package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"uuid"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
)

const (
	defaultSearchPage     = 1
	defaultSearchPageSize = 10
	maxSearchPageSize     = 100
)

type PaperService struct {
	repo         domain.Repository
	storage      objectstorage.Store
	teiExtractor pdfextractor.Extractor
}

func NewPaperService(repo domain.Repository, storage objectstorage.Store) *PaperService {
	return &PaperService{
		repo:         repo,
		storage:      storage,
		teiExtractor: nil,
	}
}

func NewPaperServiceWithExtras(repo domain.Repository, storage objectstorage.Store, extractor pdfextractor.Extractor) *PaperService {
	return &PaperService{
		repo:         repo,
		storage:      storage,
		teiExtractor: extractor,
	}
}

func (s *PaperService) List(ctx context.Context) ([]domain.Paper, error) {
	return s.repo.List(ctx)
}

func (s *PaperService) GetByUUID(ctx context.Context, uuid string) (domain.Paper, error) {
	return s.repo.GetByUUID(ctx, strings.TrimSpace(uuid))
}

func (s *PaperService) GetByDOI(ctx context.Context, doi string) (domain.Paper, error) {
	return s.repo.GetByDOI(ctx, strings.TrimSpace(doi))
}

func (s *PaperService) Create(ctx context.Context, paper domain.Paper) (domain.Paper, error) {
	paper.UUID = uuid.New().String()
	paper = paper.Normalize()
	if err := paper.Validate(); err != nil {
		return domain.Paper{}, err
	}

	return s.repo.Save(ctx, paper)
}

func (s *PaperService) Update(ctx context.Context, uuid string, paper domain.Paper) error {
	uuid = strings.TrimSpace(uuid)
	paper = paper.Normalize()

	if paper.UUID != uuid {
		return domain.ErrUUIDMismatch
	}

	if err := paper.Validate(); err != nil {
		return err
	}

	return s.repo.Update(ctx, uuid, paper)
}

func (s *PaperService) Delete(ctx context.Context, uuid string) error {
	uuid = strings.TrimSpace(uuid)
	if err := s.deleteCleanup(ctx, uuid); err != nil {
		slog.ErrorContext(ctx, "failed to clean up paper files", "uuid", uuid, "error", err)
	}
	return s.repo.Delete(ctx, uuid)
}

func (s *PaperService) deleteCleanup(ctx context.Context, uuid string) error {
	paper, err := s.GetByUUID(ctx, uuid)
	if err != nil {
		return err
	}
	attachments := []struct {
		key    string
		detach func(context.Context, string) error
	}{
		{paper.StorageKeyPDF, s.repo.DetachPDF},
		{paper.StorageKeyAnnotatedPDF, s.repo.DetachAnnotatedPDF},
		{paper.StorageKeyFulltextTEI, s.repo.DetachFulltextTEI},
	}

	var errs []error
	for _, attachment := range attachments {
		if attachment.key == "" {
			continue
		}
		if err := s.storage.Delete(ctx, attachment.key); err != nil && !errors.Is(err, objectstorage.ErrObjectNotFound) {
			errs = append(errs, fmt.Errorf("failed to delete stored file %q: %w", attachment.key, err))
			continue
		}
		if err := attachment.detach(ctx, paper.UUID); err != nil {
			errs = append(errs, fmt.Errorf("failed to detach file %q: %w", attachment.key, err))
		}
	}
	return errors.Join(errs...)
}

func (s *PaperService) Search(ctx context.Context, opts domain.SearchOptions) (domain.SearchResult, error) {
	opts.Query = strings.ToLower(strings.TrimSpace(opts.Query))
	opts.SortBy = strings.ToLower(strings.TrimSpace(opts.SortBy))

	opts.Page = max(defaultSearchPage, opts.Page)

	if opts.PageSize < 1 {
		opts.PageSize = defaultSearchPageSize
	}
	opts.PageSize = min(maxSearchPageSize, opts.PageSize)

	if opts.SortBy != "" && opts.SortBy != "title" && opts.SortBy != "year" {
		return domain.SearchResult{}, domain.ErrInvalidSearch
	}

	return s.repo.Search(ctx, opts)
}
