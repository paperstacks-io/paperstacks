package application

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
)

type testTEIExtractor func(context.Context, io.Reader) ([]byte, error)

func (extract testTEIExtractor) ExtractFulltext(ctx context.Context, pdf io.Reader) ([]byte, error) {
	return extract(ctx, pdf)
}

func TestExtractPDFUnavailable(t *testing.T) {
	for _, tt := range []struct {
		name    string
		service *PaperService
	}{
		{name: "missing extractor", service: NewPaperService(nil, mockObjectStorage{})},
		{name: "missing storage", service: NewPaperServiceWithExtras(nil, nil, testTEIExtractor(func(context.Context, io.Reader) ([]byte, error) {
			panic("extractor called without storage")
		}))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.service.CanExtractPDF() {
				t.Fatal("PDF extraction reported available")
			}
			key, err := tt.service.ExtractPDF(t.Context(), "paper")
			if key != "" || !errors.Is(err, ErrPDFExtractionUnavailable) {
				t.Fatalf("ExtractPDF() = %q, %v; want empty key and ErrPDFExtractionUnavailable", key, err)
			}
		})
	}
}

func TestExtractPDF(t *testing.T) {
	const (
		paperUUID = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"
		pdfKey    = "archive/original.pdf"
		pdf       = "%PDF-1.4 original"
		teiKey    = "papers/" + paperUUID + "/fulltext.tei.xml"
		tei       = "<TEI/>"
	)
	extractErr := errors.New("extraction failed")
	putErr := errors.New("upload failed")

	for _, tt := range []struct {
		name       string
		tei        string
		extractErr error
		putErr     error
		wantErr    error
	}{
		{name: "stores and attaches TEI", tei: tei},
		{name: "extraction fails", extractErr: extractErr, wantErr: extractErr},
		{name: "extraction is empty", tei: " \n", wantErr: pdfextractor.ErrEmptyExtraction},
		{name: "upload fails", tei: tei, putErr: putErr, wantErr: putErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := memory.NewRepository()
			if _, err := repo.Save(ctx, domain.Paper{UUID: paperUUID, StorageKeyPDF: pdfKey}); err != nil {
				t.Fatal(err)
			}
			store := mockObjectStorage{objects: map[string]storedPDF{pdfKey: {body: []byte(pdf)}}}
			store.onPut = func() error {
				paper, err := repo.GetByUUID(ctx, paperUUID)
				if err != nil || paper.StorageKeyFulltextTEI != "" {
					t.Fatalf("TEI key before upload completed = %q, err = %v", paper.StorageKeyFulltextTEI, err)
				}
				return tt.putErr
			}
			extractor := testTEIExtractor(func(_ context.Context, r io.Reader) ([]byte, error) {
				got, err := io.ReadAll(r)
				if err != nil || string(got) != pdf {
					t.Fatalf("extractor input = %q, err = %v", got, err)
				}
				return []byte(tt.tei), tt.extractErr
			})

			service := NewPaperServiceWithExtras(repo, store, extractor)
			if !service.CanExtractPDF() {
				t.Fatal("PDF extraction reported unavailable with both dependencies configured")
			}
			key, err := service.ExtractPDF(ctx, " "+paperUUID+" ")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ExtractPDF error = %v, want %v", err, tt.wantErr)
			}
			paper, err := repo.GetByUUID(ctx, paperUUID)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != nil {
				if key != "" || paper.StorageKeyFulltextTEI != "" {
					t.Fatalf("after failure, returned key = %q, attached key = %q", key, paper.StorageKeyFulltextTEI)
				}
				if _, exists := store.objects[teiKey]; tt.putErr == nil && exists {
					t.Fatal("TEI uploaded even though extraction failed")
				}
				return
			}
			if key != teiKey || paper.StorageKeyFulltextTEI != teiKey {
				t.Fatalf("returned key = %q, attached key = %q, want %q", key, paper.StorageKeyFulltextTEI, teiKey)
			}
			obj := store.objects[key]
			if string(obj.body) != tei || obj.info.ContentType != "application/xml" || obj.info.Size != int64(len(tei)) {
				t.Fatalf("stored TEI = %q, info = %+v", obj.body, obj.info)
			}
		})
	}
}
