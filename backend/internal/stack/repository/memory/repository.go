package memory

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/stack/domain"
)

type PaperGetter interface {
	GetByUUID(context.Context, string) (paperDomain.Paper, error)
}

type Repository struct {
	paperGetter       PaperGetter
	mu                sync.RWMutex
	data              []domain.Stack
	countPublicCache  int
	countPublicDirty  bool
	statsByOwnerCache map[string]domain.Stats
}

func NewRepository(paperGetter PaperGetter) *Repository {
	return &Repository{
		paperGetter:       paperGetter,
		data:              seedData(),
		countPublicDirty:  true,
		statsByOwnerCache: make(map[string]domain.Stats),
	}
}

// Resolve IDs before accepting a link. Callers may supply partial paper records.
func (r *Repository) ownedPapers(ctx context.Context, owner string, papers []paperDomain.Paper) ([]paperDomain.Paper, error) {
	result := slices.Clone(papers)
	for i, paper := range result {
		if r.paperGetter != nil {
			current, err := r.paperGetter.GetByUUID(ctx, paper.UUID)
			if err != nil {
				return nil, err
			}
			paper = current
		}
		if !paper.IsOwnedBy(owner) {
			return nil, paperDomain.ErrPaperForbidden
		}
		result[i] = paper
	}
	return result, nil
}

func (r *Repository) Create(ctx context.Context, stack domain.Stack) error {
	papers, err := r.ownedPapers(ctx, stack.Owner.ExternalID, stack.Papers)
	if err != nil {
		return err
	}
	stack.Papers = papers
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, item := range r.data {
		if strings.ToLower(item.Name) == strings.ToLower(stack.Name) && item.Owner.ExternalID == stack.Owner.ExternalID {
			return domain.ErrStackAlreadyExists
		}
	}

	r.data = append(r.data, stack)
	r.countPublicDirty = true
	r.invalidateStatsByOwnerLocked(stack.Owner.ExternalID)
	return nil
}

func (r *Repository) Update(ctx context.Context, modified domain.Stack) (domain.Stack, error) {
	papers, err := r.ownedPapers(ctx, modified.Owner.ExternalID, modified.Papers)
	if err != nil {
		return domain.Stack{}, err
	}
	modified.Papers = papers
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == modified.UUID && item.Owner.ExternalID == modified.Owner.ExternalID {
			r.data[i] = modified
			r.countPublicDirty = true
			r.invalidateStatsByOwnerLocked(modified.Owner.ExternalID)
			return modified, nil
		}
	}

	return domain.Stack{}, domain.ErrStackNotFound
}

func (r *Repository) Delete(ctx context.Context, uuid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.countPublicDirty = true

	for i, item := range r.data {
		if item.UUID == uuid {
			r.data = append(r.data[:i], r.data[i+1:]...)
			r.invalidateStatsByOwnerLocked(item.Owner.ExternalID)
			return nil
		}
	}

	return domain.ErrStackNotFound
}

func (r *Repository) GetByUUID(ctx context.Context, uuid string) (domain.Stack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, item := range r.data {
		if item.UUID == uuid {
			stacks := []domain.Stack{item}
			if err := r.loadPapers(ctx, stacks); err != nil {
				return domain.Stack{}, err
			}
			return stacks[0], nil
		}
	}

	return domain.Stack{}, domain.ErrStackNotFound
}

func (r *Repository) List(ctx context.Context, userExternalID string) ([]domain.Stack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stacks := make([]domain.Stack, 0)

	for _, item := range r.data {
		if item.Owner.ExternalID == userExternalID {
			stacks = append(stacks, item)
		}
	}

	if err := r.loadPapers(ctx, stacks); err != nil {
		return nil, err
	}
	return stacks, nil
}

func (r *Repository) ListPublic(ctx context.Context, userExternalID string) ([]domain.Stack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stacks := make([]domain.Stack, 0)

	for _, item := range r.data {
		if item.Owner.ExternalID == userExternalID && item.IsPublic {
			stacks = append(stacks, item)
		}
	}

	if err := r.loadPapers(ctx, stacks); err != nil {
		return nil, err
	}
	return stacks, nil
}

func (r *Repository) loadPapers(ctx context.Context, stacks []domain.Stack) error {
	if r.paperGetter == nil {
		return nil
	}
	for i := range stacks {
		papers := slices.Clone(stacks[i].Papers)[:0]
		for _, paper := range stacks[i].Papers {
			current, err := r.paperGetter.GetByUUID(ctx, paper.UUID)
			if errors.Is(err, paperDomain.ErrPaperNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			papers = append(papers, current)
		}
		stacks[i].Papers = papers
	}
	return nil
}

func (r *Repository) CountPublic(ctx context.Context) (int, error) {
	r.mu.RLock()
	if !r.countPublicDirty {
		count := r.countPublicCache
		r.mu.RUnlock()
		return count, nil
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.countPublicDirty {
		return r.countPublicCache, nil
	}

	counter := 0
	for _, item := range r.data {
		if item.IsPublic {
			counter++
		}
	}

	r.countPublicCache = counter
	r.countPublicDirty = false
	return counter, nil
}

func (r *Repository) AddPaper(ctx context.Context, stackUUID string, paper paperDomain.Paper) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, s := range r.data {
		if s.UUID == stackUUID {
			papers, err := r.ownedPapers(ctx, s.Owner.ExternalID, []paperDomain.Paper{paper})
			if err != nil {
				return err
			}
			paper = papers[0]
			for _, p := range s.Papers {
				if p.UUID == paper.UUID {
					return nil
				}
			}
			r.data[i].Papers = append(r.data[i].Papers, paper)
			r.invalidateStatsByOwnerLocked(s.Owner.ExternalID)
			return nil
		}
	}
	return domain.ErrStackNotFound
}

func (r *Repository) RemovePaper(ctx context.Context, stackUUID string, paperUUID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.data {
		if item.UUID == stackUUID {
			for j, p := range item.Papers {
				if p.UUID == paperUUID {
					r.data[i].Papers = append(r.data[i].Papers[:j], r.data[i].Papers[j+1:]...)
					r.invalidateStatsByOwnerLocked(item.Owner.ExternalID)
					return nil
				}
			}
			return nil
		}
	}
	return domain.ErrStackNotFound
}

func (r *Repository) SearchPublic(ctx context.Context, opts domain.SearchOptions) (domain.SearchResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]domain.Stack, 0, len(r.data))

	for _, stack := range r.data {
		if stack.IsPublic && matchesQuery(stack, opts.Query) {
			result = append(result, stack)
		}
	}

	if opts.SortBy != "" {
		sortStacksByOrder(result, opts.SortBy, opts.Desc)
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

	items := make([]domain.Stack, 0, end-start)
	items = append(items, result[start:end]...)

	if err := r.loadPapers(ctx, items); err != nil {
		return domain.SearchResult{}, err
	}
	return domain.SearchResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		HasNext:  end < total,
	}, nil
}

func (r *Repository) SearchByOwner(ctx context.Context, userExternalID string, opts domain.SearchOptions) (domain.SearchResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]domain.Stack, 0, len(r.data))

	for _, stack := range r.data {
		if stack.Owner.ExternalID == userExternalID && matchesQuery(stack, opts.Query) {
			result = append(result, stack)
		}
	}

	if opts.SortBy != "" {
		sortStacksByOrder(result, opts.SortBy, opts.Desc)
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

	items := make([]domain.Stack, 0, end-start)
	items = append(items, result[start:end]...)
	if err := r.loadPapers(ctx, items); err != nil {
		return domain.SearchResult{}, err
	}
	return domain.SearchResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		HasNext:  end < total,
	}, nil
}

func (r *Repository) StatsByOwner(ctx context.Context, userExternalID string) (domain.Stats, error) {
	r.mu.RLock()
	if stats, ok := r.statsByOwnerCache[userExternalID]; ok {
		r.mu.RUnlock()
		return stats, nil
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	if stats, ok := r.statsByOwnerCache[userExternalID]; ok {
		return stats, nil
	}

	stats := domain.Stats{}
	for _, stack := range r.data {
		if stack.Owner.ExternalID != userExternalID {
			continue
		}

		stats.TotalStacks++
		stats.TotalPapers += len(stack.Papers)
		if stack.IsPublic {
			stats.PublicStacks++
		}
	}

	if r.statsByOwnerCache == nil {
		r.statsByOwnerCache = make(map[string]domain.Stats)
	}
	r.statsByOwnerCache[userExternalID] = stats

	return stats, nil
}

func (r *Repository) invalidateStatsByOwnerLocked(userExternalID string) {
	delete(r.statsByOwnerCache, userExternalID)
}

func sortStacksByOrder(stacks []domain.Stack, sortBy string, desc bool) {
	sort.Slice(stacks, func(i, j int) bool {
		switch sortBy {
		case "name":
			if strings.EqualFold(strings.ToLower(stacks[i].Name), strings.ToLower(stacks[j].Name)) {
				return compare(stacks[i].UUID, stacks[j].UUID, false)
			}

			return compare(strings.ToLower(stacks[i].Name), strings.ToLower(stacks[j].Name), desc)
		case "updated_at":
			if stacks[i].UpdatedAt.Equal(stacks[j].UpdatedAt) {
				return compare(stacks[i].UUID, stacks[j].UUID, false)
			}

			return compareTime(stacks[i].UpdatedAt, stacks[j].UpdatedAt, desc)

		default:
			return compare(stacks[i].UUID, stacks[j].UUID, false)
		}
	})
}

func compare[T cmp.Ordered](a, b T, desc bool) bool {
	if desc {
		return a > b
	}
	return a < b
}

func compareTime(a, b time.Time, desc bool) bool {
	if desc {
		return a.After(b)
	}

	return a.Before(b)
}

func matchesQuery(stack domain.Stack, query string) bool {
	if query == "" {
		return true
	}

	query = strings.TrimSpace(strings.ToLower(query))

	return strings.Contains(strings.ToLower(stack.Name), query)
}
