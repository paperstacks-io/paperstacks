package application

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"uuid"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
)

type deleteFailingRepository struct {
	domain.Repository
	err error
}

func (r deleteFailingRepository) Delete(context.Context, string) error {
	return r.err
}

func TestDeleteCleanupContinuesAfterFailures(t *testing.T) {
	storageErr := errors.New("original deletion failed")
	teiErr := errors.New("TEI deletion failed")
	detachErr := errors.New("original detachment failed")
	for _, tc := range []struct {
		name                          string
		storageErr, teiErr, detachErr error
		missingObjects                bool
	}{
		{name: "first storage deletion fails", storageErr: storageErr},
		{name: "first detachment fails", detachErr: detachErr},
		{name: "multiple errors are joined", storageErr: storageErr, teiErr: teiErr},
		{name: "missing objects are detached", missingObjects: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			repo := memory.NewRepository()
			paper := domain.Paper{UUID: "cleanup-paper", Title: "Keep title", StorageKeyPDF: "original.pdf", StorageKeyAnnotatedPDF: "annotated.pdf", StorageKeyFulltextTEI: "fulltext.tei"}
			var err error
			paper, err = repo.Save(ctx, paper)
			if err != nil {
				t.Fatal(err)
			}
			objects := map[string]storedPDF{"unrelated.pdf": {}}
			keys := []string{paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, paper.StorageKeyFulltextTEI}
			if !tc.missingObjects {
				for _, key := range keys {
					objects[key] = storedPDF{}
				}
			}
			var deleted []string
			store := mockObjectStorage{objects: objects, onDelete: func(key string) error {
				deleted = append(deleted, key)
				if tc.missingObjects {
					return fmt.Errorf("delete: %w", objectstorage.ErrObjectNotFound)
				}
				if key == "original.pdf" {
					return tc.storageErr
				}
				if key == "fulltext.tei" {
					return tc.teiErr
				}
				return nil
			}}
			var repository domain.Repository = repo
			if tc.detachErr != nil {
				repository = detachFailingRepository{Repository: repo, err: tc.detachErr}
			}
			service := NewPaperService(repository, store)
			err = service.deleteCleanup(ctx, " "+paper.UUID+" ")
			if tc.missingObjects && err != nil {
				t.Fatalf("missing objects: %v", err)
			}
			for _, wantErr := range []error{tc.storageErr, tc.teiErr, tc.detachErr} {
				if wantErr != nil && !errors.Is(err, wantErr) {
					t.Fatalf("error %v does not wrap %v", err, wantErr)
				}
			}
			if !reflect.DeepEqual(deleted, keys) {
				t.Fatalf("delete calls = %v, want %v", deleted, keys)
			}
			for key, wantExists := range map[string]bool{"original.pdf": tc.storageErr != nil, "annotated.pdf": false, "fulltext.tei": tc.teiErr != nil, "unrelated.pdf": true} {
				if _, exists := objects[key]; exists != wantExists {
					t.Fatalf("object %q exists = %v, want %v", key, exists, wantExists)
				}
			}
			got, err := repo.GetByUUID(ctx, paper.UUID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.storageErr == nil && tc.detachErr == nil {
				paper.StorageKeyPDF = ""
			}
			paper.StorageKeyAnnotatedPDF = ""
			if tc.teiErr == nil {
				paper.StorageKeyFulltextTEI = ""
			}
			paper.UpdatedAt = got.UpdatedAt
			if !reflect.DeepEqual(got, paper) {
				t.Fatalf("paper = %#v, want %#v", got, paper)
			}
		})
	}
}

func TestServiceDeleteCleansUpFiles(t *testing.T) {
	storageErr := errors.New("storage unavailable")
	detachErr := errors.New("detach failed")
	deleteErr := errors.New("delete failed")
	for _, tc := range []struct {
		name         string
		pdf          string
		annotated    string
		tei          string
		missingPaper bool
		storageErr   error
		detachErr    error
		deleteErr    error
		wantErr      error
	}{
		{name: "all files", pdf: "original.pdf", annotated: "annotated.pdf", tei: "fulltext.tei"},
		{name: "annotated PDF only", annotated: "annotated.pdf"},
		{name: "TEI only", tei: "fulltext.tei"},
		{name: "no files skips storage", storageErr: storageErr},
		{name: "missing paper", missingPaper: true, wantErr: domain.ErrPaperNotFound},
		{name: "storage failure still deletes paper", pdf: "original.pdf", storageErr: storageErr},
		{name: "detach failure still deletes paper", pdf: "original.pdf", detachErr: detachErr},
		{name: "cleanup failure returns repository deletion error", pdf: "original.pdf", storageErr: storageErr, deleteErr: deleteErr, wantErr: deleteErr},
		{name: "files detached before deleting paper", pdf: "original.pdf", annotated: "annotated.pdf", tei: "fulltext.tei", deleteErr: deleteErr, wantErr: deleteErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			const paperUUID = "delete-paper"
			repo := memory.NewRepository()
			paper := domain.Paper{UUID: paperUUID, StorageKeyPDF: tc.pdf, StorageKeyAnnotatedPDF: tc.annotated, StorageKeyFulltextTEI: tc.tei}
			objects := map[string]storedPDF{"unrelated.pdf": {}}
			for _, key := range []string{tc.pdf, tc.annotated, tc.tei} {
				if key != "" {
					objects[key] = storedPDF{}
				}
			}
			if !tc.missingPaper {
				if _, err := repo.Save(ctx, paper); err != nil {
					t.Fatal(err)
				}
			}
			var repository domain.Repository = repo
			if tc.detachErr != nil {
				repository = detachFailingRepository{Repository: repository, err: tc.detachErr}
			}
			if tc.deleteErr != nil {
				repository = deleteFailingRepository{Repository: repository, err: tc.deleteErr}
			}
			service := NewPaperService(repository, mockObjectStorage{objects: objects, err: tc.storageErr})
			if err := service.Delete(ctx, " "+paperUUID+" "); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Delete() error = %v, want %v", err, tc.wantErr)
			}
			for _, key := range []string{tc.pdf, tc.annotated, tc.tei} {
				if key == "" {
					continue
				}
				if _, exists := objects[key]; exists != (tc.storageErr != nil) {
					t.Fatalf("object %q exists = %v", key, exists)
				}
			}
			if _, exists := objects["unrelated.pdf"]; !exists {
				t.Fatal("deleted unrelated object")
			}
			got, err := repo.GetByUUID(ctx, paperUUID)
			if tc.wantErr == nil || tc.missingPaper {
				if !errors.Is(err, domain.ErrPaperNotFound) {
					t.Fatalf("paper after deletion: %v, want ErrPaperNotFound", err)
				}
			} else {
				if tc.deleteErr != nil && tc.storageErr == nil && tc.detachErr == nil {
					paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, paper.StorageKeyFulltextTEI = "", "", ""
				}
				if err != nil || got.StorageKeyPDF != paper.StorageKeyPDF || got.StorageKeyAnnotatedPDF != paper.StorageKeyAnnotatedPDF || got.StorageKeyFulltextTEI != paper.StorageKeyFulltextTEI {
					t.Fatalf("paper attachments after failed deletion = %#v, error = %v", got, err)
				}
			}
		})
	}
}

func TestServiceCreateNormalizesAndValidatesPaper(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	_, err := service.Create(context.Background(), domain.Paper{
		DOI:   " 10.1000/example ",
		Title: " Example Paper ",
		Type:  " journal-article ",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := service.GetByDOI(context.Background(), "10.1000/example")
	if err != nil {
		t.Fatalf("GetByDOI() error = %v", err)
	}

	_, err = uuid.Parse(got.UUID)
	if got.UUID == "" || err != nil {
		t.Fatalf("expected valid uuid, got %q", got.UUID)
	}

	if got.DOI != "10.1000/example" {
		t.Fatalf("stored DOI = %q, want %q", got.DOI, "10.1000/example")
	}

	if got.Title != "Example Paper" {
		t.Fatalf("stored title = %q, want %q", got.Title, "Example Paper")
	}

	if got.Type != domain.PublicationTypeJournalArticle {
		t.Fatalf("stored type = %q, want %q", got.Type, domain.PublicationTypeJournalArticle)
	}
}

func TestServiceCreateRejectsInvalidPublicationDate(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	_, err := service.Create(context.Background(), domain.Paper{
		DOI:             "10.1000/example",
		Title:           "Example Paper",
		PublicationDate: domain.Date{Year: 2025, Month: 2, Day: 29},
	})
	if err != domain.ErrInvalidPaper {
		t.Fatalf("Create() error = %v, want %v", err, domain.ErrInvalidPaper)
	}
}

func TestServiceCreateRejectsInvalidPublicationType(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	_, err := service.Create(context.Background(), domain.Paper{
		DOI:   "10.1000/example",
		Title: "Example Paper",
		Type:  "article",
	})
	if err != domain.ErrInvalidPaper {
		t.Fatalf("Create() error = %v, want %v", err, domain.ErrInvalidPaper)
	}
}

func TestServiceCreateRejectsInvalidStatusAndTimestamps(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		paper   domain.Paper
		wantErr bool
	}{
		{
			name:    "unknown status",
			paper:   domain.Paper{DOI: "10.1000/status", Title: "Example Paper", PublicationStatus: "prepublished"},
			wantErr: true,
		},
		{
			name:    "invalid publication status timestamp",
			paper:   domain.Paper{DOI: "10.1000/status-time", Title: "Example Paper", PublicationStatusTimestamp: "not-a-timestamp"},
			wantErr: true,
		},
		{
			name:    "invalid metadata datasource timestamp",
			paper:   domain.Paper{DOI: "10.1000/datasource-time", Title: "Example Paper", Metadata: domain.Metadata{DataSourceTimestamp: "not-a-timestamp"}},
			wantErr: true,
		},
		{
			name:  "known status and timestamps",
			paper: domain.Paper{DOI: "10.1000/valid", Title: "Example Paper", PublicationStatus: " published ", PublicationStatusTimestamp: "2026-09-07T12:00:00Z", Metadata: domain.Metadata{DataSourceTimestamp: "2026-09-07T12:00:00Z"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := NewPaperService(memory.NewRepository(), nil)
			_, err := service.Create(context.Background(), test.paper)
			if (err != nil) != test.wantErr {
				t.Fatalf("Create() error = %v, want error: %t", err, test.wantErr)
			}
		})
	}
}

func TestServiceUpdateRejectsMismatchedUUID(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	err := service.Update(context.Background(), "a4b065f1-1b88-4f50-a7fe-1177f3489fcf", domain.Paper{
		UUID:  "a4b065f1-other",
		DOI:   "10.9999/other",
		Title: "Updated",
	})
	if err != domain.ErrUUIDMismatch {
		t.Fatalf("Update() error = %v, want %v", err, domain.ErrUUIDMismatch)
	}
}
