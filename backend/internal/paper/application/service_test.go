package application

import (
	"context"
	"testing"
	"uuid"

	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
)

func TestServiceCreateNormalizesAndValidatesPaper(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	_, err := service.Create(context.Background(), domain.Paper{
		DOI:   " 10.1000/example ",
		Title: " Example Paper ",
		Type:  " journal-article ",
	}, userDomain.User{ExternalID: "owner"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := service.GetByDOI(context.Background(), "owner", "10.1000/example")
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
	}, userDomain.User{ExternalID: "owner"})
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
	}, userDomain.User{ExternalID: "owner"})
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
			_, err := service.Create(context.Background(), test.paper, userDomain.User{ExternalID: "owner"})
			if (err != nil) != test.wantErr {
				t.Fatalf("Create() error = %v, want error: %t", err, test.wantErr)
			}
		})
	}
}

func TestServiceUpdateRejectsMismatchedUUID(t *testing.T) {
	t.Parallel()

	service := NewPaperService(memory.NewRepository(), nil)

	err := service.Update(context.Background(), "owner", "a4b065f1-1b88-4f50-a7fe-1177f3489fcf", domain.Paper{
		UUID:  "a4b065f1-other",
		DOI:   "10.9999/other",
		Title: "Updated",
	})
	if err != domain.ErrUUIDMismatch {
		t.Fatalf("Update() error = %v, want %v", err, domain.ErrUUIDMismatch)
	}
}
