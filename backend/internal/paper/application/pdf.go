package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
)

// UploadPDF uploads a PDF to object storage and returns the assigned key.
func (s *PaperService) UploadPDF(
	ctx context.Context,
	userID string,
	opts domain.UploadPDFOptions,
) (string, error) {
	paper, err := s.getOwnedPaper(ctx, userID, opts.PaperUUID)
	if err != nil {
		return "", err
	}
	opts.PaperUUID = paper.UUID
	key, err := s.storePDF(ctx, opts, "upload.pdf")
	if err != nil {
		return "", err
	}
	if err := s.attachPDF(ctx, userID, opts.PaperUUID, key); err != nil {
		return "", fmt.Errorf("failed to update paper PDF key: %w", err)
	}

	annotationErr := s.deleteAnnotatedPDF(ctx, paper)
	teiErr := s.deleteFulltextTEI(ctx, paper)
	if err := errors.Join(annotationErr, teiErr); err != nil {
		return key, fmt.Errorf("PDF uploaded, but cleanup failed: %w", err)
	}
	return key, nil
}

// UploadAnnotatedPDF uploads an annotated PDF and returns its storage key.
func (s *PaperService) UploadAnnotatedPDF(ctx context.Context, userID string, opts domain.UploadPDFOptions) (string, error) {
	paper, err := s.getOwnedPaper(ctx, userID, opts.PaperUUID)
	if err != nil {
		return "", err
	}
	opts.PaperUUID = paper.UUID
	key, err := s.storePDF(ctx, opts, "annotated.pdf")
	if err != nil {
		return "", err
	}
	if err := s.repo.AttachAnnotatedPDF(ctx, userID, strings.TrimSpace(opts.PaperUUID), key); err != nil {
		return "", fmt.Errorf("failed to update paper PDF key: %w", err)
	}
	return key, nil
}

func (s *PaperService) storePDF(ctx context.Context, opts domain.UploadPDFOptions, objectName string) (string, error) {
	if opts.Size > domain.PDFMaxFileSize {
		return "", domain.ErrFileSizeExceeded
	}

	pdfReader, pdfSize, err := domain.ValidatePDF(opts.File)
	if err != nil {
		return "", err
	}

	storageKey := fmt.Sprintf("papers/%s/%s", opts.PaperUUID, objectName)

	_, err = s.storage.Put(ctx, objectstorage.PutObjectInput{
		Key:         storageKey,
		Body:        pdfReader,
		Size:        pdfSize,
		ContentType: domain.PDFContentType,
		Metadata:    map[string]string{"filename": opts.FileName},
	})
	if err != nil {
		return "", fmt.Errorf("failed to store physical file: %w", err)
	}

	return storageKey, nil
}

func (s *PaperService) attachPDF(ctx context.Context, userID string, paperUUID string, storageKey string) error {
	storageKey = strings.TrimSpace(storageKey)
	if storageKey == "" {
		return domain.ErrInvalidPaper
	}
	return s.repo.AttachPDF(ctx, userID, strings.TrimSpace(paperUUID), storageKey)
}

// DeletePDF deletes both uploaded and annotated PDFs and clears their attachment keys.
func (s *PaperService) DeletePDF(ctx context.Context, userID string, paperUUID string) error {
	paper, err := s.getOwnedPaper(ctx, userID, paperUUID)
	if err != nil {
		return err
	}
	if paper.StorageKeyPDF == "" {
		return nil
	}
	if err := s.deleteFromStorage(ctx, paper.StorageKeyPDF); err != nil {
		return err
	}
	if err := s.detachPDF(ctx, userID, paper.UUID); err != nil {
		return fmt.Errorf("failed to detach PDF %q: %w", paper.StorageKeyPDF, err)
	}

	annotationErr := s.deleteAnnotatedPDF(ctx, paper)
	teiErr := s.deleteFulltextTEI(ctx, paper)
	if err := errors.Join(annotationErr, teiErr); err != nil {
		return fmt.Errorf("PDF uploaded, but cleanup failed: %w", err)
	}

	return nil
}

func (s *PaperService) DeleteAnnotatedPDF(ctx context.Context, userID string, paperUUID string) error {
	paper, err := s.getOwnedPaper(ctx, userID, paperUUID)
	if err != nil {
		return err
	}

	return s.deleteAnnotatedPDF(ctx, paper)
}

func (s *PaperService) deleteAnnotatedPDF(ctx context.Context, paper domain.Paper) error {
	if paper.StorageKeyAnnotatedPDF == "" {
		return nil
	}

	if err := s.deleteFromStorage(ctx, paper.StorageKeyAnnotatedPDF); err != nil {
		return err
	}

	if err := s.detachAnnotatedPDF(ctx, paper.Owner.ExternalID, paper.UUID); err != nil {
		return err
	}

	return nil
}

func (s *PaperService) deleteFromStorage(ctx context.Context, key string) error {
	if err := s.storage.Delete(ctx, key); err != nil && !errors.Is(err, objectstorage.ErrObjectNotFound) {
		return fmt.Errorf("failed to delete stored PDF %q: %w", key, err)
	}
	return nil
}

func (s *PaperService) detachPDF(ctx context.Context, userID string, paperUUID string) error {
	return s.repo.DetachPDF(ctx, userID, paperUUID)
}

func (s *PaperService) detachAnnotatedPDF(ctx context.Context, userID string, paperUUID string) error {
	return s.repo.DetachAnnotatedPDF(ctx, userID, paperUUID)
}

// OpenStorageFile opens a file from object storage. The caller must close its body.
func (s *PaperService) OpenStorageFile(ctx context.Context, storageKey string) (*domain.StorageFile, error) {
	object, err := s.storage.Get(ctx, storageKey)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}

	fileName := object.Info.Metadata["filename"]
	if fileName == "" {
		fileName = strings.TrimPrefix(storageKey, "papers/")
	}

	return &domain.StorageFile{
		Body:        object.Body,
		FileName:    fileName,
		ContentType: object.Info.ContentType,
		Size:        object.Info.Size,
	}, nil
}

func (s *PaperService) PDFExists(ctx context.Context, storageKey string) (bool, error) {
	return s.storage.Exists(ctx, storageKey)
}
