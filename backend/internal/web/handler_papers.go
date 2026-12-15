package web

import (
	"errors"
	"html/template"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"uuid"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor/tei"
)

func handlePapersSearch(
	logger *slog.Logger,
	tmpl *template.Template,
	paperService *paperApp.PaperService,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		search := normalizeFormParam(r.FormValue("search"))
		sortByRaw := normalizeFormParam(r.FormValue("sortBy"))
		pageStr := normalizeFormParam(r.FormValue("page"))

		sortBy, _ := strings.CutPrefix(sortByRaw, "+")
		sortBy, desc := strings.CutPrefix(sortBy, "-")

		page, _ := strconv.Atoi(pageStr)
		opts := paperDomain.SearchOptions{
			Query:  search,
			SortBy: sortBy,
			Desc:   desc,
			Page:   page,
		}
		result, err := paperService.Search(r.Context(), opts)
		if err != nil {
			logger.Error("read papers", "error", err.Error())
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		data := papersListData{
			Items:         result.Items,
			Total:         result.Total,
			Page:          result.Page,
			PageSize:      result.PageSize,
			HasNext:       result.HasNext,
			PrevPage:      result.Page - 1,
			NextPage:      result.Page + 1,
			SearchOptions: opts,
			Pagination:    BuildPagination(result.Total, result.PageSize, result.Page),
		}

		templateName := "papers/partials/papers-list"
		if err := tmpl.ExecuteTemplate(w, templateName, data); err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	})
}

func requireViewerOwner(w http.ResponseWriter, r *http.Request, service *paperApp.PaperService) bool {
	paper, err := service.GetByUUID(r.Context(), r.PathValue("paperUUID"))
	if errors.Is(err, paperDomain.ErrPaperNotFound) {
		http.NotFound(w, r)
		return false
	}
	if err != nil {
		http.Error(w, "Could not load paper.", http.StatusInternalServerError)
		return false
	}
	session, _ := commonauth.SessionFromContext(r.Context())
	if !paper.IsOwnedBy(session.UserID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

func handlePaperPDFViewer(tmpl *template.Template, hankoAPIURL string, service *paperApp.PaperService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paperUUID, err := uuid.Parse(r.PathValue("paperUUID"))
		if err != nil {
			http.Error(w, "invalid paper uuid", http.StatusBadRequest)
			return
		}

		if !requireViewerOwner(w, r, service) {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := struct {
			pageData
			PDFURL string
		}{
			pageData: newPageData(r, hankoAPIURL),
			PDFURL:   "/papers/" + paperUUID.String() + "/pdf",
		}
		renderTemplate(w, r, tmpl, data)
	})
}

func handlePaperPDFExtractedViewer(tmpl *template.Template, hankoAPIURL string, service *paperApp.PaperService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paperUUID := r.PathValue("paperUUID")

		if !requireViewerOwner(w, r, service) {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := struct {
			pageData
			PaperUUID string
		}{
			pageData:  newPageData(r, hankoAPIURL),
			PaperUUID: paperUUID,
		}
		renderTemplate(w, r, tmpl, data)
	})
}

func handlePaperPDFExtractedContent(tmpl *template.Template, paperService *paperApp.PaperService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paperUUID, err := uuid.Parse(r.PathValue("paperUUID"))
		if err != nil {
			http.Error(w, "invalid paper uuid", http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		paper, err := paperService.GetByUUID(ctx, paperUUID.String())
		if err != nil {
			if errors.Is(err, paperDomain.ErrPaperNotFound) {
				http.NotFound(w, r)
			} else {
				http.Error(w, "Could not load the paper.", http.StatusInternalServerError)
			}
			return
		}

		session, _ := commonauth.SessionFromContext(ctx)
		if r.Method == http.MethodPost && !paper.IsOwnedBy(session.UserID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		key := paper.StorageKeyFulltextTEI
		var file *paperDomain.StorageFile
		if key != "" {
			file, err = paperService.OpenStorageFile(ctx, key)
		}
		if key == "" || errors.Is(err, objectstorage.ErrObjectNotFound) {
			if r.Method != http.MethodPost || paper.StorageKeyPDF == "" {
				http.NotFound(w, r)
				return
			}
			key, err = paperService.ExtractFulltextTEI(ctx, session.UserID, paperUUID.String())
			if err != nil {
				switch {
				case errors.Is(err, paperDomain.ErrPaperForbidden):
					http.Error(w, "forbidden", http.StatusForbidden)
				case errors.Is(err, paperApp.ErrPDFExtractionUnavailable):
					http.Error(w, "PDF extraction is unavailable.", http.StatusServiceUnavailable)
				case errors.Is(err, paperDomain.ErrPaperNotFound):
					http.NotFound(w, r)
				default:
					http.Error(w, "Could not extract bibliographic data from the PDF.", http.StatusInternalServerError)
				}
				return
			}
			file, err = paperService.OpenStorageFile(ctx, key)
		}

		if err != nil {
			http.Error(w, "Could not open the extracted bibliographic data.", http.StatusInternalServerError)
			return
		}
		defer file.Body.Close()

		doc, err := tei.Decode(file.Body)
		if err != nil {
			http.Error(w, "Could not read the extracted bibliographic data.", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := tmpl.ExecuteTemplate(w, "papers/partials/pdf-extracted-content", doc); err != nil {
			http.Error(w, "Could not display the extracted bibliographic data.", http.StatusInternalServerError)
		}
	})
}

func handlePaperUploadAnnotatedPDF(logger *slog.Logger, paperService *paperApp.PaperService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paperUUID, err := uuid.Parse(r.PathValue("paperUUID"))
		if err != nil {
			http.Error(w, "invalid paper uuid", http.StatusBadRequest)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != paperDomain.PDFContentType {
			http.Error(w, "expected application/pdf", http.StatusUnsupportedMediaType)
			return
		}

		session, _ := commonauth.SessionFromContext(r.Context())
		_, err = paperService.UploadAnnotatedPDF(r.Context(), session.UserID, paperDomain.UploadPDFOptions{
			PaperUUID: paperUUID.String(),
			FileName:  "annotated.pdf",
			File:      http.MaxBytesReader(w, r.Body, paperDomain.PDFMaxFileSize),
			Size:      r.ContentLength,
		})
		var sizeErr *http.MaxBytesError
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, paperDomain.ErrPaperForbidden):
			http.Error(w, "forbidden", http.StatusForbidden)
		case errors.Is(err, paperDomain.ErrPaperNotFound):
			http.Error(w, "paper not found", http.StatusNotFound)
		case errors.Is(err, paperDomain.ErrFileSizeExceeded), errors.As(err, &sizeErr):
			http.Error(w, "annotated PDF exceeds 10 MiB", http.StatusRequestEntityTooLarge)
		case errors.Is(err, paperDomain.ErrInvalidFileType):
			http.Error(w, "invalid PDF", http.StatusUnprocessableEntity)
		default:
			logger.Error("upload annotated PDF", "paperUUID", paperUUID.String(), "error", err)
			http.Error(w, "could not save annotated PDF", http.StatusInternalServerError)
		}
	})
}

func handlePaperDownloadPDF(
	logger *slog.Logger,
	paperService *paperApp.PaperService,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paperUUID := r.PathValue("paperUUID")
		if paperUUID == "" {
			http.Error(w, "missing paper uuid", http.StatusBadRequest)
			return
		}

		paper, err := paperService.GetByUUID(r.Context(), paperUUID)
		if err != nil {
			logger.Error("get paper before PDF download", "paperUUID", paperUUID, "error", err.Error())
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		key := paper.StorageKeyPDF
		if key == "" {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}

		if paper.StorageKeyAnnotatedPDF != "" {
			key = paper.StorageKeyAnnotatedPDF
		}

		pdf, err := paperService.OpenStorageFile(r.Context(), key)
		if err != nil {
			logger.Error("open paper PDF", "paperUUID", paperUUID, "error", err.Error())
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		defer pdf.Body.Close()

		w.Header().Set("Content-Type", paperDomain.PDFContentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{
			"filename": pdf.FileName,
		}))
		if _, err := io.Copy(w, pdf.Body); err != nil {
			logger.Error("stream paper PDF", "paperUUID", paperUUID, "error", err.Error())
		}
	})
}
