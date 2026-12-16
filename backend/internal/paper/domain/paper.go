package domain

import (
	"strings"
	"time"
	"uuid"

	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
)

// Paper represents a scientific publication with bibliographic metadata,
// authors, and associated files.
type Paper struct {
	// UUID (Version 4) is uniquely identifies a paper across the whole application
	UUID string

	// Owner identifies the user who owns the paper across all stacks.
	Owner userDomain.User

	// DOI is the Digital Object Identifier that uniquely identifies
	// the publication (e.g. "10.1145/1234567.1234568").
	DOI string

	// Title is the full title of the publication.
	Title string

	// TitleShort is an abbreviated version of the title used for citations.
	TitleShort string

	// Authors lists all authors who contributed to the publication.
	Authors []Author

	// PublicationDate is the date the work was published or made public.
	// It supports year, year-month, and full-date precision.
	PublicationDate Date

	// PublicationStatus describes the publication state
	// (e.g., "published", "preprint", or "retracted").
	PublicationStatus string

	// PublicationStatusTimestamp records when the publication status was changed
	// or generated, expressed as an ISO 8601 timestamp.
	PublicationStatusTimestamp string

	// Abstract contains the summary of the publication.
	Abstract string

	// Keywords contains search keywords associated with the paper.
	Keywords []string

	// Type classifies the bibliographic kind of the Paper.
	Type PublicationType

	// StorageKeyPDF contains the object storage key of the paper's PDF.
	StorageKeyPDF string

	// StorageKeyAnnotatedPDF contains the object storage key of the annotated PDF.
	StorageKeyAnnotatedPDF string

	// StorageKeyFulltextTEI contains the object storage key of the full text in TEI format.
	StorageKeyFulltextTEI string

	// Metadata contains detailed bibliographic metadata for the publication.
	Metadata Metadata

	// CreatedAt records when the paper record was initially created.
	CreatedAt time.Time

	// UpdatedAt records when the paper record was last modified.
	UpdatedAt time.Time
}

// IsOwnedBy checks the authenticated external ID against the persisted owner.
func (p Paper) IsOwnedBy(userID string) bool {
	return strings.TrimSpace(userID) != "" && p.Owner.ExternalID == userID
}

func (p Paper) Normalize() Paper {
	p.DOI = strings.TrimSpace(p.DOI)
	p.Title = strings.TrimSpace(p.Title)
	p.TitleShort = strings.TrimSpace(p.TitleShort)
	p.PublicationStatus = strings.TrimSpace(p.PublicationStatus)
	p.PublicationStatusTimestamp = strings.TrimSpace(p.PublicationStatusTimestamp)
	p.Abstract = strings.TrimSpace(p.Abstract)
	p.Type = PublicationType(strings.TrimSpace(string(p.Type)))
	p.Metadata = p.Metadata.Normalize()

	for i := range p.Authors {
		p.Authors[i] = p.Authors[i].Normalize()
	}

	p.StorageKeyPDF = strings.TrimSpace(p.StorageKeyPDF)
	p.StorageKeyAnnotatedPDF = strings.TrimSpace(p.StorageKeyAnnotatedPDF)
	p.StorageKeyFulltextTEI = strings.TrimSpace(p.StorageKeyFulltextTEI)

	for i := range p.Keywords {
		p.Keywords[i] = strings.TrimSpace(p.Keywords[i])
	}

	return p
}

func (p Paper) Validate() error {
	_, err := uuid.Parse(p.UUID)
	if err != nil {
		return ErrInvalidPaper
	}

	if strings.TrimSpace(p.DOI) == "" {
		return ErrInvalidPaper
	}

	if strings.TrimSpace(p.Title) == "" {
		return ErrInvalidPaper
	}

	if !p.PublicationDate.IsValid() {
		return ErrInvalidPaper
	}

	if !p.Type.IsValid() ||
		!isValidPublicationStatus(strings.TrimSpace(p.PublicationStatus)) ||
		!isValidTimestamp(strings.TrimSpace(p.PublicationStatusTimestamp)) ||
		!isValidTimestamp(strings.TrimSpace(p.Metadata.DataSourceTimestamp)) {
		return ErrInvalidPaper
	}

	return nil
}

func isValidPublicationStatus(status string) bool {
	switch status {
	case "", "draft", "submitted", "under_review", "accepted", "rejected", "camera_ready", "published", "preprint", "withdrawn":
		return true
	default:
		return false
	}
}

func isValidTimestamp(timestamp string) bool {
	if timestamp == "" {
		return true
	}

	_, err := time.Parse(time.RFC3339, timestamp)
	return err == nil
}
