package memory

import (
	"cmp"
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
)

type Repository struct {
	mu   sync.RWMutex
	data []domain.Paper
}

func NewRepository() *Repository {
	return &Repository{data: seedData()}
}

func (r *Repository) GetByUUID(_ context.Context, uuid string) (domain.Paper, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, item := range r.data {
		if item.UUID == uuid {
			return item, nil
		}
	}

	return domain.Paper{}, domain.ErrPaperNotFound
}

func (r *Repository) GetByDOI(_ context.Context, userID string, doi string) (domain.Paper, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, item := range r.data {
		if item.IsOwnedBy(userID) && item.DOI == doi {
			return item, nil
		}
	}

	return domain.Paper{}, domain.ErrPaperNotFound
}

func (r *Repository) List(_ context.Context) ([]domain.Paper, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]domain.Paper, 0, len(r.data))
	for _, item := range r.data {
		out = append(out, item)
	}

	return out, nil
}

func (r *Repository) Save(_ context.Context, paper domain.Paper) (domain.Paper, error) {
	if strings.TrimSpace(paper.Owner.ExternalID) == "" {
		return domain.Paper{}, domain.ErrInvalidPaper
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, item := range r.data {
		if item.UUID == paper.UUID || (paper.DOI != "" && item.IsOwnedBy(paper.Owner.ExternalID) && item.DOI == paper.DOI) {
			return domain.Paper{}, domain.ErrPaperAlreadyExists
		}
	}

	paper.CreatedAt = time.Now().UTC()
	paper.UpdatedAt = paper.CreatedAt
	r.data = append(r.data, paper)
	return paper, nil
}

func (r *Repository) Update(_ context.Context, userID string, uuid string, paper domain.Paper) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == uuid && item.IsOwnedBy(userID) {
			if item.DOI != paper.DOI {
				for _, other := range r.data {
					if other.UUID != uuid && paper.DOI != "" && other.IsOwnedBy(userID) && other.DOI == paper.DOI {
						return domain.ErrPaperAlreadyExists
					}
				}
			}
			paper.StorageKeyPDF = item.StorageKeyPDF
			paper.StorageKeyAnnotatedPDF = item.StorageKeyAnnotatedPDF
			paper.StorageKeyFulltextTEI = item.StorageKeyFulltextTEI
			paper.Owner = item.Owner
			paper.CreatedAt = item.CreatedAt
			paper.UpdatedAt = time.Now().UTC()
			r.data[i] = paper
			return nil
		}
	}

	return domain.ErrPaperNotFound
}

func (r *Repository) AttachPDF(_ context.Context, userID string, uuid string, storageKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == uuid && item.IsOwnedBy(userID) {
			r.data[i].StorageKeyPDF = storageKey
			r.data[i].UpdatedAt = time.Now().UTC()
			return nil
		}
	}

	return domain.ErrPaperNotFound
}

func (r *Repository) AttachAnnotatedPDF(_ context.Context, userID string, uuid string, storageKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == uuid && item.IsOwnedBy(userID) {
			r.data[i].StorageKeyAnnotatedPDF = storageKey
			r.data[i].UpdatedAt = time.Now().UTC()
			return nil
		}
	}

	return domain.ErrPaperNotFound
}

func (r *Repository) AttachFulltextTEI(_ context.Context, userID string, uuid string, storageKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == uuid && item.IsOwnedBy(userID) {
			r.data[i].StorageKeyFulltextTEI = storageKey
			r.data[i].UpdatedAt = time.Now().UTC()
			return nil
		}
	}

	return domain.ErrPaperNotFound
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

func (r *Repository) Delete(_ context.Context, userID string, uuid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == uuid && item.IsOwnedBy(userID) {
			r.data = append(r.data[:i], r.data[i+1:]...)
			return nil
		}
	}

	return domain.ErrPaperNotFound
}

func (r *Repository) Search(_ context.Context, opts domain.SearchOptions) (domain.SearchResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]domain.Paper, 0, len(r.data))

	for _, paper := range r.data {
		if matchesQuery(paper, opts.Query) {
			result = append(result, paper)
		}
	}

	if opts.SortBy != "" {
		sortPapersByOrder(result, opts.SortBy, opts.Desc)
	}

	page := max(1, opts.Page)

	pageSize := len(result)
	if opts.PageSize > 0 {
		pageSize = opts.PageSize
	}
	pageSize = max(1, pageSize)

	total := len(result)
	start := min((page-1)*pageSize, total)
	end := min(start+pageSize, total)

	items := make([]domain.Paper, 0, end-start)
	items = append(items, result[start:end]...)

	return domain.SearchResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		HasNext:  end < total,
	}, nil
}

func sortPapersByOrder(papers []domain.Paper, sortBy string, desc bool) {
	sort.Slice(papers, func(i, j int) bool {
		a, b := papers[i], papers[j]
		switch sortBy {
		case "title":
			if a.Title != b.Title {
				return compare(a.Title, b.Title, desc)
			}
		case "year":
			if order := a.PublicationDate.Compare(b.PublicationDate); order != 0 {
				return compare(order, 0, desc)
			}
		}
		if a.DOI != b.DOI {
			return a.DOI < b.DOI
		}
		return a.UUID < b.UUID
	})
}

func compare[T cmp.Ordered](a, b T, desc bool) bool {
	if desc {
		return a > b
	}

	return a < b
}

func containsText(slice []string, text string) bool {
	for _, v := range slice {
		if strings.Contains(strings.ToLower(v), text) {
			return true
		}
	}
	return false
}

func matchesQuery(paper domain.Paper, query string) bool {
	if query == "" {
		return true
	}

	if strings.Contains(strings.ToLower(paper.Title), query) {
		return true
	}

	return containsText(paper.Keywords, query)
}
