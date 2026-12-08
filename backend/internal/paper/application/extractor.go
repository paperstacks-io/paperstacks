package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
)

// ErrPDFExtractionUnavailable indicates that PDF extraction is not configured.
var ErrPDFExtractionUnavailable = errors.New("PDF extraction is unavailable")

// CanExtractPDF reports whether the extractor and object storage are configured.
func (s *PaperService) CanExtractPDF() bool {
	return s.teiExtractor != nil && s.storage != nil
}

// ExtractPDF extracts TEI from the paper's original PDF and returns the stored TEI key.
func (s *PaperService) ExtractPDF(ctx context.Context, paperUUID string) (string, error) {
	if !s.CanExtractPDF() {
		return "", ErrPDFExtractionUnavailable
	}

	paper, err := s.GetByUUID(ctx, paperUUID)
	if err != nil {
		return "", err
	}
	if paper.StorageKeyPDF == "" {
		return "", errors.New("paper has no original PDF")
	}

	pdf, err := s.OpenPDF(ctx, paper.StorageKeyPDF)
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
	if err := s.repo.AttachFulltextTEI(ctx, paper.UUID, key); err != nil {
		return "", fmt.Errorf("attach fulltext TEI: %w", err)
	}
	return key, nil
}

func (s *PaperService) OpenPDFTEI(ctx context.Context, storageKey string) (io.ReadCloser, error) {
	object, err := s.storage.Get(ctx, storageKey)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}

	return object.Body, nil
}
