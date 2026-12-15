package memory

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
)

func TestPDFAttachmentPreservesPaperEdits(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository()
	paper := domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "test-paper", Title: "Original", Authors: []domain.Author{{NameLast: "Author"}}, Metadata: domain.Metadata{Publisher: "Publisher"}}
	paper.StorageKeyAnnotatedPDF = "pdf/annotated.pdf"
	want, err := repo.Save(ctx, paper)
	if err != nil {
		t.Fatal(err)
	}
	if want.CreatedAt.IsZero() || !want.UpdatedAt.Equal(want.CreatedAt) {
		t.Fatalf("saved timestamps = %v, %v", want.CreatedAt, want.UpdatedAt)
	}
	if err := repo.AttachPDF(ctx, "owner", paper.UUID, "pdf/test.pdf"); err != nil {
		t.Fatal(err)
	}
	want.StorageKeyPDF = "pdf/test.pdf"
	if err := repo.AttachFulltextTEI(ctx, "owner", paper.UUID, "tei/fulltext.xml"); err != nil {
		t.Fatal(err)
	}
	want.StorageKeyFulltextTEI = "tei/fulltext.xml"
	got, err := repo.GetByUUID(ctx, paper.UUID)
	if !got.UpdatedAt.After(want.UpdatedAt) {
		t.Fatalf("attaching files did not advance UpdatedAt: %v", got.UpdatedAt)
	}
	want.UpdatedAt = got.UpdatedAt
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after attach = %#v, %v; want %#v", got, err, want)
	}

	paper.Title = "Edited"
	paper.StorageKeyAnnotatedPDF = ""
	if err := repo.Update(ctx, "owner", paper.UUID, paper); err != nil {
		t.Fatal(err)
	}
	want.Title = paper.Title
	got, err = repo.GetByUUID(ctx, paper.UUID)
	if !got.UpdatedAt.After(want.UpdatedAt) {
		t.Fatalf("editing paper did not advance UpdatedAt: %v", got.UpdatedAt)
	}
	want.UpdatedAt = got.UpdatedAt
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after stale edit = %#v, %v; want %#v", got, err, want)
	}
	if err := repo.DetachPDF(ctx, "owner", paper.UUID); err != nil {
		t.Fatal(err)
	}
	detached, err := repo.GetByUUID(ctx, paper.UUID)
	if err != nil || !detached.UpdatedAt.After(want.UpdatedAt) {
		t.Fatalf("detaching PDF did not advance UpdatedAt: %v, %v", detached.UpdatedAt, err)
	}
	if detached.StorageKeyAnnotatedPDF != want.StorageKeyAnnotatedPDF {
		t.Fatalf("detaching the original PDF changed the annotated key to %q", detached.StorageKeyAnnotatedPDF)
	}
	if err := repo.DetachAnnotatedPDF(ctx, "owner", paper.UUID); err != nil {
		t.Fatal(err)
	}
	if err := repo.DetachFulltextTEI(ctx, "owner", paper.UUID); err != nil {
		t.Fatal(err)
	}
	// A stale edit must not restore a removed attachment either.
	if err := repo.Update(ctx, "owner", paper.UUID, got); err != nil {
		t.Fatal(err)
	}
	want.StorageKeyPDF = ""
	want.StorageKeyAnnotatedPDF = ""
	want.StorageKeyFulltextTEI = ""
	got, err = repo.GetByUUID(ctx, paper.UUID)
	if !got.UpdatedAt.After(detached.UpdatedAt) {
		t.Fatalf("stale edit did not advance UpdatedAt: %v", got.UpdatedAt)
	}
	want.UpdatedAt = got.UpdatedAt
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove and stale edit = %#v, %v; want %#v", got, err, want)
	}
}

func TestPDFAttachmentMissingPaper(t *testing.T) {
	repo := NewRepository()
	ctx := context.Background()
	if err := repo.AttachPDF(ctx, "owner", "missing", "pdf/test.pdf"); !errors.Is(err, domain.ErrPaperNotFound) {
		t.Fatalf("AttachPDF error = %v, want ErrPaperNotFound", err)
	}
	if err := repo.DetachPDF(ctx, "owner", "missing"); !errors.Is(err, domain.ErrPaperNotFound) {
		t.Fatalf("DetachPDF error = %v, want ErrPaperNotFound", err)
	}
	if err := repo.AttachFulltextTEI(ctx, "owner", "missing", "tei/fulltext.xml"); !errors.Is(err, domain.ErrPaperNotFound) {
		t.Fatalf("AttachFulltextTEI error = %v, want ErrPaperNotFound", err)
	}
	if err := repo.DetachFulltextTEI(ctx, "owner", "missing"); !errors.Is(err, domain.ErrPaperNotFound) {
		t.Fatalf("DetachFulltextTEI error = %v, want ErrPaperNotFound", err)
	}
}

func TestRepositoryGetByUUID(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	ctx := context.Background()
	uuid := "ac4345f6-da8c-54c2-9365-73f9bdee8cad"
	res, err := repo.GetByUUID(ctx, uuid)
	if err != nil {
		t.Fatalf("GetByUUID() err = %v, want nil", err)
	}

	if res.UUID != uuid {
		t.Fatalf("GetByUUID() = %q, want %q", res.UUID, uuid)
	}

	uuid = "458a3f14-7242-5d63-bcd0-a37c79e4856a"
	res, err = repo.GetByUUID(ctx, uuid)
	if err != nil {
		t.Fatalf("GetByUUID() err = %v, want nil", err)
	}

	if res.UUID != uuid {
		t.Fatalf("GetByUUID() = %q, want %q", res.UUID, uuid)
	}
}

func TestRepositorySaveReturnsAlreadyExists(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	_, err := repo.Save(context.Background(), domain.Paper{
		Owner: userDomain.User{ExternalID: "owner"},
		UUID:  "36583bb4-8cdc-554e-bcf5-f67b60d0b290",
		Title: "duplicate",
	})
	if err != domain.ErrPaperAlreadyExists {
		t.Fatalf("Save() error = %v, want %v", err, domain.ErrPaperAlreadyExists)
	}
}

func TestRepositorySearchByTitle(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{Query: "exploratory testing: a multiple"})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("Search() returned %d papers, want 1", len(result.Items))
	}
	if result.Items[0].DOI != "10.1109/ISESE.2005.1541817" {
		t.Fatalf("Search() DOI = %q, want %q", result.Items[0].DOI, "10.1109/isese.2005.1541817")
	}
}

func TestRepositorySearchByKeyword(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{Query: "gui testing"})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Items) != 21 {
		t.Fatalf("Search() returned %d papers, want 21", len(result.Items))
	}
}

func TestRepositorySearchEmptyQueryReturnsAllPapers(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{})

	expected := 326
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if result.Total != expected {
		t.Fatalf("Search() total = %d, want %d", result.Total, expected)
	}
	if len(result.Items) != expected {
		t.Fatalf("Search() items = %d, want %d", len(result.Items), expected)
	}
}

func TestRepositorySearchSortByYearDescending(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{SortBy: "year", Desc: true})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Items) != 326 {
		t.Fatalf("Search() returned %d papers, want 326", len(result.Items))
	}
	if result.Items[0].DOI != "10.1002/stvr.70024" {
		t.Fatalf("Search() first DOI = %q, want %q", result.Items[0].DOI, "10.1002/stvr.70024")
	}
}

func TestRepositorySearchPaginatesResults(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{SortBy: "title", Page: 2, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}

	if result.Total != 326 {
		t.Fatalf("Search() total = %d, want 326", result.Total)
	}
	if len(result.Items) != 10 {
		t.Fatalf("Search() items = %d, want 10", len(result.Items))
	}
	if result.Page != 2 {
		t.Fatalf("Search() page = %d, want 2", result.Page)
	}
	if result.PageSize != 10 {
		t.Fatalf("Search() pageSize = %d, want 10", result.PageSize)
	}
	if !result.HasNext {
		t.Fatalf("Search() hasNext = false, want true")
	}
}

func TestRepositorySearchNoResultReturnsEmpty(t *testing.T) {
	t.Parallel()

	repo := NewRepository()

	result, err := repo.Search(context.Background(), domain.SearchOptions{Query: "nonexistent title"})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Items) != 0 {
		t.Fatalf("Search() result = %v, want empty slice", len(result.Items))
	}
}

func TestPaperOwnership(t *testing.T) {
	repo := NewRepository()
	ctx := t.Context()
	p := domain.Paper{UUID: "owned", Owner: userDomain.User{ExternalID: " "}}
	if _, err := repo.Save(ctx, p); !errors.Is(err, domain.ErrInvalidPaper) {
		t.Fatalf("missing owner: %v", err)
	}
	p.Owner.ExternalID = "original"
	if _, err := repo.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Owner.ExternalID = "other"
	if err := repo.Update(ctx, "original", p.UUID, p); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByUUID(ctx, p.UUID)
	if err != nil || got.Owner.ExternalID != "original" {
		t.Fatalf("owner after update = %+v, error = %v", got.Owner, err)
	}
}

func TestDOIUniquenessAndSortingAcrossOwners(t *testing.T) {
	ctx := t.Context()
	repo := &Repository{}
	a := domain.Paper{UUID: "a", DOI: "10.1/same", Title: "Zulu", Owner: userDomain.User{ExternalID: "alice"}}
	b := domain.Paper{UUID: "b", DOI: a.DOI, Title: "Alpha", Owner: userDomain.User{ExternalID: "bob"}}
	c := domain.Paper{UUID: "c", DOI: "10.1/other", Title: "Middle", Owner: a.Owner}
	for _, p := range []domain.Paper{a, b, c} {
		if _, err := repo.Save(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	result, err := repo.Search(ctx, domain.SearchOptions{SortBy: "title"})
	if err != nil || len(result.Items) != 3 || result.Items[0].UUID != "b" || result.Items[2].UUID != "a" {
		t.Fatalf("sort order: %+v, %v", result.Items, err)
	}
	c.DOI = a.DOI
	if err := repo.Update(ctx, "alice", c.UUID, c); err != domain.ErrPaperAlreadyExists {
		t.Fatalf("duplicate within owner: %v", err)
	}
	b.DOI = "10.1/other"
	if err := repo.Update(ctx, "bob", b.UUID, b); err != nil {
		t.Fatalf("independent update: %v", err)
	}
}
