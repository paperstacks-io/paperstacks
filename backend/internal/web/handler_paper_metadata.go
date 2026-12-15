package web

import (
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	doiDomain "github.com/paperstacks.io/paperstacks/internal/doi/domain"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
)

func handleStackPaperMetadataSubmit(logger *slog.Logger, tmpl *template.Template, paperService *paperApp.PaperService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail := func(status int, message string) {
			if err := renderErrorToastStatus(w, tmpl, status, message); err != nil {
				logger.Error("render paper metadata error", "error", err)
			}
		}
		ctx := r.Context()

		stackUUID := r.PathValue("stackUUID")
		paperBeforeChange, err := paperService.GetByUUID(ctx, r.PathValue("paperUUID"))
		if err != nil {
			if errors.Is(err, paperDomain.ErrPaperNotFound) {
				fail(http.StatusNotFound, "Paper not found.")
				return
			}
			fail(http.StatusInternalServerError, "Unable to get paper before update")
			return
		}

		session, _ := commonauth.SessionFromContext(ctx)
		if !paperBeforeChange.IsOwnedBy(session.UserID) {
			fail(http.StatusForbidden, "Only the owner can edit this paper.")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, oneMiB)
		if err := r.ParseForm(); err != nil {
			fail(http.StatusBadRequest, "The paper metadata form could not be read.")
			return
		}
		paper, err := bindPaperMetadataForm(paperBeforeChange, r.PostForm)
		if err != nil {
			fail(http.StatusUnprocessableEntity, err.Error())
			return
		}
		switch err := paperService.Update(ctx, session.UserID, paperBeforeChange.UUID, paper); {
		case err == nil:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := tmpl.ExecuteTemplate(w, "stacks/partials/paper-metadata", paperInfoData{Paper: paper, StackUUID: stackUUID}); err != nil {
				logger.Error("render saved paper metadata", "error", err)
			}
		case errors.Is(err, paperDomain.ErrPaperForbidden):
			fail(http.StatusForbidden, "Only the owner can edit this paper.")
		case errors.Is(err, paperDomain.ErrPaperAlreadyExists):
			fail(http.StatusConflict, "Another paper already uses this DOI.")
		case errors.Is(err, paperDomain.ErrPaperNotFound):
			fail(http.StatusNotFound, "The paper could not be found.")
		case errors.Is(err, paperDomain.ErrInvalidPaper):
			fail(http.StatusUnprocessableEntity, "The paper metadata is invalid.")
		default:
			logger.Error("save paper metadata", "paperUUID", paperBeforeChange.UUID, "error", err)
			fail(http.StatusInternalServerError, "Paper metadata could not be saved. Please try again.")
		}
	})
}

func bindPaperMetadataForm(paper paperDomain.Paper, form url.Values) (paperDomain.Paper, error) {
	for name, field := range map[string]*string{
		"title": &paper.Title, "doi": &paper.DOI,
		"journal_title": &paper.Metadata.JournalTitle, "journal_abbreviation": &paper.Metadata.JournalAbbrev,
		"book_title": &paper.Metadata.BookTitle, "series_title": &paper.Metadata.SeriesTitle,
		"event_title": &paper.Metadata.EventTitle, "event_location": &paper.Metadata.EventLocation,
		"institution": &paper.Metadata.Institution, "volume": &paper.Metadata.Volume,
		"issue": &paper.Metadata.Issue, "pages": &paper.Metadata.Pages,
	} {
		if form.Has(name) {
			*field = strings.TrimSpace(form.Get(name))
		}
	}
	if paper.Title == "" {
		return paperDomain.Paper{}, errors.New("enter a title")
	}
	if !doiDomain.IsValid(paper.DOI) {
		return paperDomain.Paper{}, errors.New("enter a valid DOI")
	}
	if form.Has("publication_date") {
		date, err := parsePaperMetadataDate(strings.TrimSpace(form.Get("publication_date")))
		if err != nil {
			return paperDomain.Paper{}, err
		}
		paper.PublicationDate = date
	}

	first, middle, last := form["nameFirst"], form["nameMiddle"], form["nameLast"]
	indexes := form["authorIndex"]
	indexed := form.Has("authorCount")
	invalidAuthors := errors.New("author fields do not match this paper. Reopen the editor and try again")
	if len(middle) != len(first) || len(last) != len(first) {
		return paperDomain.Paper{}, invalidAuthors
	}
	if indexed && (form.Get("authorCount") != strconv.Itoa(len(paper.Authors)) || len(indexes) != len(first)) ||
		!indexed && (len(indexes) != 0 || len(first) != len(paper.Authors)) {
		return paperDomain.Paper{}, invalidAuthors
	}
	authors := make([]paperDomain.Author, 0, len(first))
	previousIndex := -1
	for i := range first {
		author := paperDomain.Author{
			NameFirst:  strings.TrimSpace(first[i]),
			NameMiddle: strings.TrimSpace(middle[i]),
			NameLast:   strings.TrimSpace(last[i]),
		}
		if indexed && indexes[i] == "" {
			if author != (paperDomain.Author{}) {
				authors = append(authors, author)
			}
			continue
		}
		index := i
		if indexed {
			var err error
			index, err = strconv.Atoi(indexes[i])
			if err != nil || index <= previousIndex || index >= len(paper.Authors) {
				return paperDomain.Paper{}, invalidAuthors
			}
			previousIndex = index
		}
		author.Affiliation = paper.Authors[index].Affiliation
		author.ORCID = paper.Authors[index].ORCID
		authors = append(authors, author)
	}

	paper.Authors = authors
	// PaperService normalizes slices in place. Keep the stored paper untouched until the update succeeds.
	paper.Keywords = slices.Clone(paper.Keywords)
	paper.Metadata.ISBN = slices.Clone(paper.Metadata.ISBN)
	paper.Metadata.ISSN = slices.Clone(paper.Metadata.ISSN)
	paper.Metadata.References = slices.Clone(paper.Metadata.References)
	return paper, nil
}

func parsePaperMetadataDate(value string) (paperDomain.Date, error) {
	if value == "" {
		return paperDomain.Date{}, nil
	}
	switch len(value) {
	case 4, 7, 10:
		parsed, err := time.Parse(time.DateOnly[:len(value)], value)
		if err == nil && parsed.Year() > 0 {
			date := paperDomain.Date{Year: parsed.Year()}
			if len(value) >= 7 {
				date.Month = int(parsed.Month())
			}
			if len(value) == 10 {
				date.Day = parsed.Day()
			}
			return date, nil
		}
	}
	return paperDomain.Date{}, errors.New("Enter a valid publication date in YYYY, YYYY-MM, or YYYY-MM-DD format")
}
