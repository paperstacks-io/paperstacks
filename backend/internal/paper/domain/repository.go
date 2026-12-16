package domain

import (
	"context"
	"errors"
)

var (
	ErrPaperForbidden     = errors.New("paper access forbidden")
	ErrPaperNotFound      = errors.New("paper not found")
	ErrPaperAlreadyExists = errors.New("paper already exists")
	ErrInvalidPaper       = errors.New("invalid paper")
	ErrUUIDMismatch       = errors.New("paper UUID does not match")
	ErrInvalidSearch      = errors.New("invalid search options")
)

type Repository interface {
	// queries
	GetByUUID(ctx context.Context, uuid string) (Paper, error)
	GetByDOI(ctx context.Context, userID string, doi string) (Paper, error)
	Search(ctx context.Context, opts SearchOptions) (SearchResult, error)
	List(ctx context.Context) ([]Paper, error)

	// commands
	Save(ctx context.Context, paper Paper) (Paper, error)
	// Update preserves ownership and storage keys. Use the attachment methods to change them.
	Update(ctx context.Context, userID string, uuid string, paper Paper) error
	AttachPDF(ctx context.Context, userID string, uuid string, storageKey string) error
	AttachAnnotatedPDF(ctx context.Context, userID string, uuid string, storageKey string) error
	// AttachFulltextTEI records a stored TEI object. An empty key clears the attachment.
	AttachFulltextTEI(ctx context.Context, userID string, uuid string, storageKey string) error
	DetachPDF(ctx context.Context, userID string, uuid string) error
	DetachAnnotatedPDF(ctx context.Context, userID string, uuid string) error
	DetachFulltextTEI(ctx context.Context, userID string, uuid string) error
	// Delete removes the paper and clears both PDF attachments.
	Delete(ctx context.Context, userID string, uuid string) error
}

type SearchOptions struct {
	Query    string
	SortBy   string
	Desc     bool
	Page     int
	PageSize int
}

type SearchResult struct {
	Items    []Paper
	Total    int
	Page     int
	PageSize int
	HasNext  bool
}
