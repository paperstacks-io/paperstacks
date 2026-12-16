package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
)

// ErrPDFExtractionUnavailable indicates that PDF extraction is not configured.
var ErrPDFExtractionUnavailable = errors.New("PDF extraction is unavailable")

// DeleteFulltextTEI deletes the stored TEI document and clears its attachment key.
func (s *PaperService) DeleteFulltextTEI(ctx context.Context, userID string, paperUUID string) error {
	paper, err := s.getOwnedPaper(ctx, userID, paperUUID)
	if err != nil {
		return err
	}
	return s.deleteFulltextTEI(ctx, paper)
}

func (s *PaperService) deleteFulltextTEI(ctx context.Context, paper domain.Paper) error {
	if paper.StorageKeyFulltextTEI == "" {
		return nil
	}
	if err := s.storage.Delete(ctx, paper.StorageKeyFulltextTEI); err != nil && !errors.Is(err, objectstorage.ErrObjectNotFound) {
		return fmt.Errorf("delete fulltext TEI %q: %w", paper.StorageKeyFulltextTEI, err)
	}
	if err := s.repo.DetachFulltextTEI(ctx, paper.Owner.ExternalID, paper.UUID); err != nil {
		return fmt.Errorf("detach fulltext TEI %q: %w", paper.StorageKeyFulltextTEI, err)
	}
	return nil
}

// CanExtractPDF reports whether the extractor and object storage are configured.
func (s *PaperService) CanExtractPDF() bool {
	return s.teiExtractor != nil && s.storage != nil
}

// ExtractFulltextTEI extracts TEI from the paper's original PDF and returns the stored TEI key.
func (s *PaperService) ExtractFulltextTEI(ctx context.Context, userID string, paperUUID string) (string, error) {
	if !s.CanExtractPDF() {
		return "", ErrPDFExtractionUnavailable
	}

	paper, err := s.getOwnedPaper(ctx, userID, paperUUID)
	if err != nil {
		return "", err
	}
	if paper.StorageKeyPDF == "" {
		return "", errors.New("paper has no original PDF")
	}

	pdf, err := s.OpenStorageFile(ctx, paper.StorageKeyPDF)
	if err != nil {
		return "", err
	}
	defer pdf.Body.Close()

	tei, err := s.teiExtractor.ExtractFulltext(ctx, pdf.Body)
	if err != nil {
		return "", fmt.Errorf("extract fulltext TEI: %w", err)
	}
	if len(bytes.TrimSpace(tei)) == 0 {
		return "", pdfextractor.ErrEmptyExtraction
	}

	key := fmt.Sprintf("papers/%s/fulltext.tei.xml", paper.UUID)
	_, err = s.storage.Put(ctx, objectstorage.PutObjectInput{
		Key:         key,
		Body:        bytes.NewReader(tei),
		Size:        int64(len(tei)),
		ContentType: "application/xml",
	})
	if err != nil {
		return "", fmt.Errorf("store fulltext TEI: %w", err)
	}
	if err := s.repo.AttachFulltextTEI(ctx, userID, paper.UUID, key); err != nil {
		return "", fmt.Errorf("attach fulltext TEI: %w", err)
	}
	return key, nil
}
