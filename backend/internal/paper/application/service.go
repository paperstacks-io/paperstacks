// Package application provides paper application services.
package application

import (
	"context"
	"strings"
	"uuid"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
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

func (s *PaperService) GetByDOI(ctx context.Context, userID string, doi string) (domain.Paper, error) {
	return s.repo.GetByDOI(ctx, userID, strings.TrimSpace(doi))
}

func (s *PaperService) Create(ctx context.Context, paper domain.Paper, owner userDomain.User) (domain.Paper, error) {
	if strings.TrimSpace(owner.ExternalID) == "" {
		return domain.Paper{}, domain.ErrInvalidPaper
	}
	paper.Owner = owner
	paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, paper.StorageKeyFulltextTEI = "", "", ""
	paper.UUID = uuid.New().String()
	paper = paper.Normalize()
	if err := paper.Validate(); err != nil {
		return domain.Paper{}, err
	}

	return s.repo.Save(ctx, paper)
}

func (s *PaperService) getOwnedPaper(ctx context.Context, userID, uuid string) (domain.Paper, error) {
	paper, err := s.GetByUUID(ctx, uuid)
	if err != nil {
		return domain.Paper{}, err
	}
	if !paper.IsOwnedBy(userID) {
		return domain.Paper{}, domain.ErrPaperForbidden
	}
	return paper, nil
}

func (s *PaperService) Update(ctx context.Context, userID string, uuid string, paper domain.Paper) error {
	uuid = strings.TrimSpace(uuid)

	if paper.UUID != uuid {
		return domain.ErrUUIDMismatch
	}
	current, err := s.getOwnedPaper(ctx, userID, uuid)
	if err != nil {
		return err
	}
	paper.Owner = current.Owner
	paper = paper.Normalize()

	if err := paper.Validate(); err != nil {
		return err
	}

	return s.repo.Update(ctx, userID, uuid, paper)
}

func (s *PaperService) Delete(ctx context.Context, userID string, uuid string) error {
	paper, err := s.getOwnedPaper(ctx, userID, uuid)
	if err != nil {
		return err
	}
	return s.repo.Delete(ctx, userID, paper.UUID)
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
