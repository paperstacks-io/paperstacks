package web

import (
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	doiDomain "github.com/paperstacks.io/paperstacks/internal/doi/domain"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
	stackApp "github.com/paperstacks.io/paperstacks/internal/stack/application"
	stackDomain "github.com/paperstacks.io/paperstacks/internal/stack/domain"
)

func handleStackPaperMetadataSubmit(logger *slog.Logger, tmpl *template.Template, paperService *paperApp.PaperService, stackService *stackApp.StackService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail := func(status int, message string) {
			if err := renderErrorToastStatus(w, tmpl, status, message); err != nil {
				logger.Error("render paper metadata error", "error", err)
			}
		}
		ctx := r.Context()
		session, _ := commonauth.SessionFromContext(ctx)

		stackID, stackIDErr := uuid.Parse(r.PathValue("stackUUID"))
		paperID, paperIDErr := uuid.Parse(r.PathValue("paperUUID"))
		if stackIDErr != nil || paperIDErr != nil {
			fail(http.StatusBadRequest, "Invalid stack or paper identifier.")
			return
		}
		stack, err := stackService.GetByUUID(ctx, stackID.String())
		if errors.Is(err, stackDomain.ErrStackNotFound) {
			fail(http.StatusNotFound, "The stack could not be found.")
			return
		}
		if err != nil {
			logger.Error("load stack for paper metadata update", "error", err)
			fail(http.StatusInternalServerError, "The stack could not be loaded.")
			return
		}
		if stack.Owner.ExternalID != session.UserID {
			fail(http.StatusForbidden, "Only the stack owner can edit its paper metadata.")
			return
		}
		paperUUID := paperID.String()
		index := slices.IndexFunc(stack.Papers, func(paper paperDomain.Paper) bool { return paper.UUID == paperUUID })
		if index < 0 {
			fail(http.StatusNotFound, "The paper does not belong to this stack.")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, oneMiB)
		if err := r.ParseForm(); err != nil {
			fail(http.StatusBadRequest, "The paper metadata form could not be read.")
			return
		}
		paper, err := bindPaperMetadataForm(stack.Papers[index], r.PostForm)
		if err != nil {
			fail(http.StatusUnprocessableEntity, err.Error())
			return
		}
		switch err := paperService.Update(ctx, paperUUID, paper); {
		case err == nil:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := tmpl.ExecuteTemplate(w, "stacks/partials/paper-metadata", paperInfoData{Paper: paper, StackUUID: stack.UUID}); err != nil {
				logger.Error("render saved paper metadata", "error", err)
			}
		case errors.Is(err, paperDomain.ErrPaperAlreadyExists):
			fail(http.StatusConflict, "Another paper already uses this DOI.")
		case errors.Is(err, paperDomain.ErrPaperNotFound):
			fail(http.StatusNotFound, "The paper could not be found.")
		case errors.Is(err, paperDomain.ErrInvalidPaper):
			fail(http.StatusUnprocessableEntity, "The paper metadata is invalid.")
		default:
			logger.Error("save paper metadata", "paperUUID", paperUUID, "error", err)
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
		return paperDomain.Paper{}, errors.New("Enter a title")
	}
	if !doiDomain.IsValid(paper.DOI) {
		return paperDomain.Paper{}, errors.New("Enter a valid DOI")
	}
	if form.Has("publication_date") {
		date, err := parsePaperMetadataDate(strings.TrimSpace(form.Get("publication_date")))
		if err != nil {
			return paperDomain.Paper{}, err
		}
		paper.PublicationDate = date
	}

	first, middle, last := form["nameFirst"], form["nameMiddle"], form["nameLast"]
	if len(first) != len(paper.Authors) || len(middle) != len(first) || len(last) != len(first) {
		return paperDomain.Paper{}, errors.New("The author fields do not match this paper. Reopen the editor and try again")
	}
	// PaperService normalizes slices in place. Keep the stored paper untouched until the update succeeds.
	paper.Authors = slices.Clone(paper.Authors)
	paper.Keywords = slices.Clone(paper.Keywords)
	paper.Metadata.ISBN = slices.Clone(paper.Metadata.ISBN)
	paper.Metadata.ISSN = slices.Clone(paper.Metadata.ISSN)
	paper.Metadata.References = slices.Clone(paper.Metadata.References)
	for i := range paper.Authors {
		paper.Authors[i].NameFirst = strings.TrimSpace(first[i])
		paper.Authors[i].NameMiddle = strings.TrimSpace(middle[i])
		paper.Authors[i].NameLast = strings.TrimSpace(last[i])
	}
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
