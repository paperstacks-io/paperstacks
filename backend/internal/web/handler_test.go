package web

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/common/config"
	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
	paperMemory "github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	stackApp "github.com/paperstacks.io/paperstacks/internal/stack/application"
	stackDomain "github.com/paperstacks.io/paperstacks/internal/stack/domain"
	stackMemory "github.com/paperstacks.io/paperstacks/internal/stack/repository/memory"
	userApplication "github.com/paperstacks.io/paperstacks/internal/user/application"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
	userMemory "github.com/paperstacks.io/paperstacks/internal/user/repository/memory"
)

func viewerPaperService(t *testing.T) *paperApp.PaperService {
	t.Helper()
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(t.Context(), paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "11111111-1111-4111-8111-111111111111"}); err != nil {
		t.Fatal(err)
	}
	return paperApp.NewPaperService(repo, nil)
}

func TestPaperPDFViewerRoute(t *testing.T) {
	mux := http.NewServeMux()
	if err := AddRoute(mux, config.Config{}, slog.Default(), viewerPaperService(t), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	const pdfURL = "/papers/11111111-1111-4111-8111-111111111111/pdf"
	const path = pdfURL + "/viewer"

	req := httptest.NewRequest(http.MethodGet, path+"?page=2", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if want := "/auth?next=" + url.QueryEscape(path+"?page=2"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("signed-out response = %d, Location %q, want 303 and %q", rec.Code, rec.Header().Get("Location"), want)
	}

	req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Body.String(), `<embedpdf-viewer src="`+pdfURL+`"`) {
		t.Fatalf("signed-in response = %d, Content-Type %q, body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/papers/invalid/pdf/viewer", nil).WithContext(req.Context())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid UUID response = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandlePaperPDFViewerProvidesPDFURL(t *testing.T) {
	tmpl := template.Must(template.New("base").Parse("{{ .PDFURL }}"))
	req := httptest.NewRequest(http.MethodGet, "/papers/11111111-1111-4111-8111-111111111111/pdf/viewer", nil)
	req.SetPathValue("paperUUID", "11111111-1111-4111-8111-111111111111")
	rec := httptest.NewRecorder()
	req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
	handlePaperPDFViewer(tmpl, "", viewerPaperService(t)).ServeHTTP(rec, req)
	if want := "/papers/11111111-1111-4111-8111-111111111111/pdf"; rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("viewer response = %d, body %q, want 200 and %q", rec.Code, rec.Body.String(), want)
	}
}

type extractedPDFTestStore struct {
	objectstorage.Store
	key string
	xml string
}

func (s *extractedPDFTestStore) Get(_ context.Context, key string) (*objectstorage.Object, error) {
	s.key = key
	return &objectstorage.Object{Body: io.NopCloser(strings.NewReader(s.xml))}, nil
}

func TestPaperPDFExtractedRoutes(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const extractedURL = "/papers/" + paperUUID + "/pdf/extracted"
	const storageKey = "papers/" + paperUUID + "/fulltext.tei.xml"
	const tei = `<TEI xmlns="http://www.tei-c.org/ns/1.0">
		<teiHeader><fileDesc><titleStmt><title>Example &lt;script&gt;</title></titleStmt></fileDesc></teiHeader>
		<text><back><listBibl><biblStruct><analytic><title>Cited paper</title></analytic></biblStruct></listBibl></back></text>
	</TEI>`
	const contentURL = extractedURL + "/viewer/content"
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(t.Context(), paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, StorageKeyFulltextTEI: storageKey}); err != nil {
		t.Fatal(err)
	}
	store := &extractedPDFTestStore{xml: tei}
	mux := http.NewServeMux()
	if err := AddRoute(mux, config.Config{}, testLogger(), paperApp.NewPaperService(repo, store), nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	ctx := commonauth.ContextWithSession(t.Context(), &commonauth.Session{IsValid: true, UserID: "owner"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, extractedURL+"/viewer", nil).WithContext(ctx))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `hx-post="`+extractedURL+`"`) ||
		!strings.Contains(rec.Body.String(), `hx-trigger="load"`) ||
		!strings.Contains(rec.Body.String(), "loading-spinner") || store.key != "" {
		t.Fatalf("viewer response = %d, storage key = %q, body = %q", rec.Code, store.key, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, extractedURL, nil).WithContext(ctx))
	if rec.Code != http.StatusMethodNotAllowed || store.key != "" {
		t.Fatalf("removed download route response = %d, storage key = %q", rec.Code, store.key)
	}

	fragment := httptest.NewRequest(http.MethodGet, contentURL, nil)
	fragment.Header.Set("HX-Request", "true")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, fragment)
	if want := "/auth?next=" + url.QueryEscape(contentURL); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != want || store.key != "" {
		t.Fatalf("signed-out fragment response = %d, Location = %q, storage key = %q",
			rec.Code, rec.Header().Get("Location"), store.key)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, fragment.WithContext(ctx))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Body.String(), "Example &lt;script&gt;") ||
		!strings.Contains(rec.Body.String(), "Cited paper") || store.key != storageKey {
		t.Fatalf("fragment response = %d, Content-Type = %q, storage key = %q, body = %q",
			rec.Code, rec.Header().Get("Content-Type"), store.key, rec.Body.String())
	}

	store.xml = "<TEI"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, fragment.WithContext(ctx))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("malformed XML response = %d, body = %q", rec.Code, rec.Body.String())
	}
}

type uploadPDFTestStore struct {
	objectstorage.Store
	input objectstorage.PutObjectInput
	body  []byte
	err   error
}

func (s *uploadPDFTestStore) Put(_ context.Context, input objectstorage.PutObjectInput) (objectstorage.ObjectInfo, error) {
	s.input = input
	var err error
	s.body, err = io.ReadAll(input.Body)
	if err != nil {
		return objectstorage.ObjectInfo{}, err
	}
	return objectstorage.ObjectInfo{}, s.err
}

func TestPaperAnnotatedPDFUploadRoute(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const originalKey = "pdf/original.pdf"
	const annotatedKey = "papers/" + paperUUID + "/annotated.pdf"
	const pdf = "%PDF-1.4\nannotated"

	for _, tt := range []struct {
		name        string
		uuid        string
		body        string
		contentType string
		signedOut   bool
		nonOwner    bool
		unknownSize bool
		wantStatus  int
	}{
		{name: "success", body: pdf, wantStatus: http.StatusNoContent},
		{name: "non-owner", body: pdf, nonOwner: true, wantStatus: http.StatusForbidden},
		{name: "signed out", body: pdf, signedOut: true, wantStatus: http.StatusSeeOther},
		{name: "invalid UUID", uuid: "invalid", body: pdf, wantStatus: http.StatusBadRequest},
		{name: "unknown paper", uuid: "22222222-2222-4222-8222-222222222222", body: pdf, wantStatus: http.StatusNotFound},
		{name: "wrong content type", body: pdf, contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType},
		{name: "invalid PDF", body: "invalid", wantStatus: http.StatusUnprocessableEntity},
		{name: "oversized PDF with unknown length", body: pdf + strings.Repeat("x", paperDomain.PDFMaxFileSize), unknownSize: true, wantStatus: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := paperMemory.NewRepository()
			if _, err := repo.Save(t.Context(), paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, StorageKeyPDF: originalKey}); err != nil {
				t.Fatal(err)
			}
			store := &uploadPDFTestStore{}
			mux := http.NewServeMux()
			if err := AddRoute(mux, config.Config{}, testLogger(), paperApp.NewPaperService(repo, store), nil, nil, nil); err != nil {
				t.Fatal(err)
			}

			id := tt.uuid
			if id == "" {
				id = paperUUID
			}
			req := httptest.NewRequest(http.MethodPut, "/papers/"+id+"/pdf/annotated", strings.NewReader(tt.body)).WithContext(t.Context())
			contentType := tt.contentType
			if contentType == "" {
				contentType = paperDomain.PDFContentType
			}
			req.Header.Set("Content-Type", contentType)
			if tt.unknownSize {
				req.ContentLength = -1
			}
			if !tt.signedOut {
				userID := "owner"
				if tt.nonOwner {
					userID = "reader"
				}
				req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: userID}))
			}
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			if res.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body = %q", res.Code, tt.wantStatus, res.Body.String())
			}

			wantKey := ""
			if tt.wantStatus == http.StatusNoContent {
				wantKey = annotatedKey
				if string(store.body) != pdf || res.Body.Len() != 0 {
					t.Fatalf("stored PDF = %q, response body = %q", store.body, res.Body.String())
				}
				if got := store.input.Metadata["filename"]; got != "annotated.pdf" {
					t.Fatalf("stored filename = %q, want annotated.pdf", got)
				}
			}
			if store.input.Key != wantKey {
				t.Fatalf("stored object key = %q, want %q", store.input.Key, wantKey)
			}
			paper, err := repo.GetByUUID(t.Context(), paperUUID)
			if err != nil || paper.StorageKeyPDF != originalKey || paper.StorageKeyAnnotatedPDF != wantKey {
				t.Fatalf("original key = %q, annotated key = %q, error = %v", paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, err)
			}
		})
	}
}

type deletePDFTestStore struct {
	objectstorage.Store
	deletedKey string
	err        error
}

func (s *deletePDFTestStore) Delete(_ context.Context, key string) error {
	s.deletedKey = key
	return s.err
}

func TestHandlePaperDeletePDF(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const stackUUID = "22222222-2222-4222-8222-222222222222"
	for _, tt := range []struct {
		name       string
		noAuth     bool
		forbidden  bool
		noPDF      bool
		wantStatus int
		storeErr   error
		wantError  string
	}{
		{name: "success", wantStatus: http.StatusOK},
		{name: "already removed", noPDF: true, wantStatus: http.StatusOK},
		{name: "forbidden", forbidden: true, wantStatus: http.StatusForbidden, wantError: "Only the paper owner"},
		{name: "storage failure", storeErr: errors.New("storage unavailable"), wantStatus: http.StatusInternalServerError, wantError: "PDF could not be removed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := paperMemory.NewRepository()
			paper := paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, Title: "Test paper"}
			if _, err := repo.Save(t.Context(), paper); err != nil {
				t.Fatal(err)
			}
			if !tt.noPDF {
				if err := repo.AttachPDF(t.Context(), "owner", paperUUID, "pdf/test.pdf"); err != nil {
					t.Fatal(err)
				}
			}
			store := &deletePDFTestStore{err: tt.storeErr}
			handler := handlePaperDeletePDF(testLogger(), testWebTemplate(t), paperApp.NewPaperService(repo, store), false, false)
			req := newStackPaperRemoveRequest(t, stackUUID, paperUUID, "owner", "owner@example.com")
			if tt.noAuth {
				req = req.WithContext(context.Background())
			}
			if tt.forbidden {
				req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{UserID: "other", IsValid: true}))
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			response := rr.Body.String()
			if rr.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rr.Code, tt.wantStatus, response)
			}
			updated, err := repo.GetByUUID(t.Context(), paperUUID)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantError != "" {
				if !strings.Contains(response, tt.wantError) || rr.Header().Get("HX-Retarget") != "#toast-host" || rr.Header().Get("HX-Reswap") != "innerHTML" {
					t.Fatalf("expected error toast containing %q: headers=%v body=%s", tt.wantError, rr.Header(), response)
				}
				if updated.StorageKeyPDF != "pdf/test.pdf" {
					t.Fatal("failed request detached PDF")
				}
			} else if updated.StorageKeyPDF != "" || !strings.Contains(response, `id="paper-pdf-`+paperUUID+`"`) ||
				!strings.Contains(response, `hx-swap-oob="innerHTML:#stack-paper-pdf-`+paperUUID+`"`) ||
				!strings.Contains(response, `aria-disabled="true"`) ||
				strings.Contains(response, `href="/papers/`+paperUUID+`/pdf/viewer"`) ||
				!strings.Contains(response, `hx-put="/stacks/`+stackUUID+`/papers/`+paperUUID+`/pdf"`) ||
				!strings.Contains(response, `type="file"`) || strings.Contains(response, "Download") || strings.Contains(response, "hx-delete") || rr.Header().Get("HX-Retarget") != "" {
				t.Fatalf("expected upload section after removal: paper=%+v body=%s", updated, response)
			}
			wantDelete := !tt.noPDF && (tt.wantError == "" || tt.storeErr != nil)
			if (store.deletedKey == "pdf/test.pdf") != wantDelete {
				t.Fatalf("unexpected storage deletion: %q", store.deletedKey)
			}
		})
	}
}

func TestPaperDeleteAnnotatedPDFRoute(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const stackUUID = "22222222-2222-4222-8222-222222222222"
	const originalKey = "pdf/original.pdf"
	const annotatedKey = "pdf/annotated.pdf"
	const pdfURL = "/stacks/" + stackUUID + "/papers/" + paperUUID + "/pdf"

	for _, tt := range []struct {
		name        string
		userID      string
		storeErr    error
		wantStatus  int
		wantDeleted string
	}{
		{name: "owner reverts PDF", userID: "owner", wantStatus: http.StatusOK, wantDeleted: annotatedKey},
		{name: "forbidden", userID: "other", wantStatus: http.StatusForbidden},
		{name: "storage failure", userID: "owner", storeErr: errors.New("storage unavailable"), wantStatus: http.StatusInternalServerError, wantDeleted: annotatedKey},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := paperMemory.NewRepository()
			paper, err := repo.Save(ctx, paperDomain.Paper{
				Owner: userDomain.User{ExternalID: "owner"},
				UUID:  paperUUID, StorageKeyPDF: originalKey, StorageKeyAnnotatedPDF: annotatedKey,
			})
			if err != nil {
				t.Fatal(err)
			}
			store := &deletePDFTestStore{err: tt.storeErr}
			mux := http.NewServeMux()
			if err := AddRoute(mux, config.Config{FeaturePDFExtractorEnabled: true}, testLogger(), paperApp.NewPaperService(repo, store), nil, nil, nil); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest(http.MethodDelete, pdfURL+"/annotated", nil)
			req = req.WithContext(commonauth.ContextWithSession(ctx, &commonauth.Session{UserID: tt.userID, IsValid: true}))
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, req)
			body := res.Body.String()
			if res.Code != tt.wantStatus || store.deletedKey != tt.wantDeleted {
				t.Fatalf("status = %d, deleted key = %q, want %d and %q; body = %s", res.Code, store.deletedKey, tt.wantStatus, tt.wantDeleted, body)
			}

			wantAnnotated := annotatedKey
			if tt.wantStatus == http.StatusOK {
				wantAnnotated = ""
				if !strings.Contains(body, `id="paper-files"`) ||
					!strings.Contains(body, `hx-delete="`+pdfURL+`"`) ||
					!strings.Contains(body, `href="/papers/`+paperUUID+`/pdf/extracted/viewer"`) ||
					strings.Contains(body, "Revert to original PDF") {
					t.Fatalf("expected the original PDF controls after reverting: %s", body)
				}
			} else if res.Header().Get("HX-Retarget") != "#toast-host" {
				t.Fatalf("expected an error toast, got %v", res.Header())
			}
			paper, err = repo.GetByUUID(ctx, paperUUID)
			if err != nil || paper.StorageKeyPDF != originalKey || paper.StorageKeyAnnotatedPDF != wantAnnotated {
				t.Fatalf("original key = %q, annotated key = %q, error = %v", paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, err)
			}
		})
	}
}

func TestHandlePaperUploadPDF(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const stackURL = "/stacks/22222222-2222-4222-8222-222222222222"
	tests := []struct {
		name        string
		content     string
		field       string
		missing     bool
		noAuth      bool
		forbidden   bool
		existingPDF bool
		malformed   bool
		wantStatus  int
		storeErr    error
		want        string
	}{
		{name: "success", wantStatus: http.StatusOK, field: "file", content: "%PDF-1.4\ncontent", want: ""},
		{name: "existing PDF with invalid upload", existingPDF: true, wantStatus: http.StatusUnprocessableEntity, field: "file", content: "not a PDF", want: "not a valid PDF"},
		{name: "malformed multipart", malformed: true, wantStatus: http.StatusBadRequest, want: "upload could not be read"},
		{name: "invalid PDF", wantStatus: http.StatusUnprocessableEntity, field: "file", content: "not a PDF", want: "not a valid PDF"},
		{name: "missing file", wantStatus: http.StatusUnprocessableEntity, field: "other", want: "Choose a PDF file"},
		{name: "missing paper", wantStatus: http.StatusNotFound, field: "file", missing: true, want: "paper could not be found"},
		{name: "forbidden", wantStatus: http.StatusForbidden, forbidden: true, field: "file", content: "%PDF-1.4", want: "Only the paper owner"},
		{name: "storage error", wantStatus: http.StatusInternalServerError, field: "file", content: "%PDF-1.4\ncontent", storeErr: errors.New("storage unavailable"), want: "could not be uploaded"},
		{name: "existing PDF with storage error", existingPDF: true, wantStatus: http.StatusInternalServerError, field: "file", content: "%PDF-1.4\ncontent", storeErr: errors.New("storage unavailable"), want: "could not be uploaded"},
		{name: "file too large", wantStatus: http.StatusRequestEntityTooLarge, field: "file", content: "%PDF-" + strings.Repeat("x", paperDomain.PDFMaxFileSize), want: "no larger than 10 MiB"},
		{name: "request too large", wantStatus: http.StatusRequestEntityTooLarge, field: "file", content: strings.Repeat("x", paperDomain.PDFMaxFileSize+int(oneMiB)), want: "no larger than 10 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := paperMemory.NewRepository()
			if !tt.missing {
				if _, err := repo.Save(t.Context(), paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, Title: "Test paper"}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.existingPDF {
				if err := repo.AttachPDF(t.Context(), "owner", paperUUID, "pdf/existing.pdf"); err != nil {
					t.Fatal(err)
				}
			}
			store := &uploadPDFTestStore{err: tt.storeErr}
			handler := handlePaperUploadPDF(testLogger(), testWebTemplate(t), paperApp.NewPaperService(repo, store), true)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			file, err := writer.CreateFormFile(tt.field, "paper.pdf")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(file, tt.content); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPut, stackURL+"/papers/"+paperUUID+"/pdf", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			if tt.malformed {
				req.Header.Set("Content-Type", "multipart/form-data; boundary=wrong-boundary")
			}
			req.SetPathValue("stackUUID", strings.TrimPrefix(stackURL, "/stacks/"))
			req.SetPathValue("paperUUID", paperUUID)
			if !tt.noAuth {
				req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{UserID: "owner", IsValid: true}))
			}
			if tt.forbidden {
				req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{UserID: "other", IsValid: true}))
			}

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != tt.wantStatus || !strings.Contains(rr.Body.String(), tt.want) {
				t.Fatalf("response = %d %s, want %d containing %q", rr.Code, rr.Body.String(), tt.wantStatus, tt.want)
			}
			paper, _ := repo.GetByUUID(t.Context(), paperUUID)
			response := strings.TrimSpace(rr.Body.String())
			if tt.wantStatus != http.StatusOK {
				if rr.Header().Get("HX-Retarget") != "#toast-host" || rr.Header().Get("HX-Reswap") != "innerHTML" ||
					!strings.Contains(response, "alert-error") || strings.Contains(response, "<form") ||
					strings.Contains(response, "aria-invalid") || strings.Contains(response, "hx-swap-oob") {
					t.Fatalf("expected error toast preserving PDF section: headers=%v body=%s", rr.Header(), response)
				}
				wantKey := ""
				if tt.existingPDF {
					wantKey = "pdf/existing.pdf"
				}
				if paper.StorageKeyPDF != wantKey {
					t.Fatalf("failed upload changed PDF key: got %q, want %q", paper.StorageKeyPDF, wantKey)
				}
				if (tt.noAuth || tt.forbidden) && store.input.Key != "" {
					t.Fatal("unauthorized upload reached object storage")
				}
				return
			}
			files, listUpdate, found := strings.Cut(response, `<div hx-swap-oob="innerHTML:#stack-paper-pdf-`+paperUUID+`">`)
			if !found || !strings.Contains(listUpdate, `href="/papers/`+paperUUID+`/pdf/viewer"`) ||
				strings.Contains(listUpdate, "aria-disabled") || strings.Count(response, "hx-swap-oob") != 1 {
				t.Fatalf("response does not enable the paper's PDF link: %s", response)
			}
			if !strings.HasPrefix(files, `<div id="paper-files"`) || !strings.Contains(files, `id="paper-pdf-`+paperUUID+`"`) ||
				!strings.HasSuffix(strings.TrimSpace(files), "</div>") {
				t.Fatalf("response is missing the PDF section: %s", response)
			}
			for _, header := range []string{"HX-Location", "HX-Retarget", "HX-Reswap"} {
				if rr.Header().Get(header) != "" {
					t.Fatalf("unexpected %s", header)
				}
			}
			if strings.Contains(response, "Paper Metadata") {
				t.Fatalf("response contains unrelated content: %s", response)
			}
			if !strings.Contains(response, "<form") ||
				!strings.Contains(response, `hx-target="#paper-files"`) ||
				!strings.Contains(response, `hx-swap="outerHTML"`) {
				t.Fatalf("form does not replace the PDF section: %s", response)
			}
			if strings.Contains(response, `type="file"`) || !strings.Contains(response, "Open") ||
				!strings.Contains(response, `href="/papers/`+paperUUID+`/pdf/extracted/viewer"`) {
				t.Fatalf("unexpected PDF controls: %s", response)
			}

			if !strings.Contains(response, `hx-delete="`+stackURL+`/papers/`+paperUUID+`/pdf"`) {
				t.Fatalf("missing stack-scoped PDF removal URL: %s", response)
			}
			if paper.StorageKeyPDF != "papers/"+paperUUID+"/upload.pdf" || string(store.body) != tt.content ||
				store.input.Metadata["filename"] != "paper.pdf" || store.input.Size != int64(len(tt.content)) ||
				store.input.ContentType != paperDomain.PDFContentType {
				t.Fatalf("PDF upload did not preserve content, metadata, or attachment: paper=%+v, input=%+v", paper, store.input)
			}
		})
	}
}

func TestPaperInfoURLsIncludeStackUUID(t *testing.T) {
	const stackUUID = "22222222-2222-4222-8222-222222222222"
	paper := paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "11111111-1111-4111-8111-111111111111", Title: "Test paper"}
	stackService := newTestStackService(paper)
	if err := stackService.Create(t.Context(), stackDomain.Stack{
		UUID: stackUUID, Name: "Upload stack", Owner: paper.Owner, Papers: []paperDomain.Paper{paper},
	}); err != nil {
		t.Fatal(err)
	}
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(t.Context(), paper); err != nil {
		t.Fatal(err)
	}
	tmpl := testWebTemplate(t)
	detailTmpl, err := pageTemplateSet(tmpl, "stacks/detail")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name    string
		handler http.Handler
		want    string
	}{
		{
			name:    "detail page",
			handler: handleStacksDetailPage(testLogger(), detailTmpl, "", stackService),
			want:    `hx-get="/stacks/` + stackUUID + `/papers/` + paper.UUID + `"`,
		},
		{
			name:    "paper partial",
			handler: handleStackPaperPartial(testLogger(), tmpl, paperApp.NewPaperService(repo, nil), "stacks/partials/paper-info", false),
			want:    `hx-put="/stacks/` + stackUUID + `/papers/` + paper.UUID + `/pdf"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/stacks/"+stackUUID, nil)
			req.SetPathValue("stackUUID", stackUUID)
			req.SetPathValue("paperUUID", paper.UUID)
			req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
			rr := httptest.NewRecorder()
			tt.handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), tt.want) {
				t.Fatalf("response = %d %s, want stack-scoped URL %s", rr.Code, rr.Body.String(), tt.want)
			}
			if tt.name == "detail page" {
				body := rr.Body.String()
				if !strings.Contains(body, `id="stack-paper-pdf-`+paper.UUID+`"`) ||
					!strings.Contains(body, `aria-disabled="true"`) ||
					strings.Contains(body, `href="/papers/`+paper.UUID+`/pdf/viewer"`) {
					t.Fatalf("detail page does not render a disabled PDF link: %s", body)
				}
			}
		})
	}
}

func TestPaperFilesExtractionFlag(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const stackUUID = "22222222-2222-4222-8222-222222222222"
	const extractionLink = `href="/papers/` + paperUUID + `/pdf/extracted/viewer"`
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(t.Context(), paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, StorageKeyPDF: "pdf/original.pdf"}); err != nil {
		t.Fatal(err)
	}

	for _, enabled := range []bool{false, true} {
		mux := http.NewServeMux()
		if err := AddRoute(mux, config.Config{FeaturePDFExtractorEnabled: enabled}, testLogger(), paperApp.NewPaperService(repo, nil), nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/stacks/"+stackUUID+"/papers/"+paperUUID, nil)
		req = req.WithContext(commonauth.ContextWithSession(t.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		shown := strings.Contains(res.Body.String(), extractionLink)
		if res.Code != http.StatusOK || shown != enabled {
			t.Errorf("feature flag = %t: status = %d, extraction link shown = %t", enabled, res.Code, shown)
		}
	}
}

func TestStackPaperMetadataFragments(t *testing.T) {
	const stackUUID = "22222222-2222-4222-8222-222222222222"
	paper := paperDomain.Paper{
		Owner: userDomain.User{ExternalID: "owner"},
		UUID:  "11111111-1111-4111-8111-111111111111",
		Title: "Test paper",
		DOI:   "10.1000/test",
		Authors: []paperDomain.Author{
			{NameFirst: "Ada", NameMiddle: "Byron", NameLast: "Lovelace"},
			{NameFirst: "Grace", NameLast: "Hopper", Affiliation: "Navy", ORCID: "0000-0002-1825-0097"},
		},
	}
	repo := paperMemory.NewRepository()
	stored, err := repo.Save(t.Context(), paper)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := AddRoute(mux, config.Config{}, testLogger(), paperApp.NewPaperService(repo, nil), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	paperURL := "/stacks/" + stackUUID + "/papers/" + paper.UUID
	metadataURL := paperURL + "/metadata"
	const form = `id="paper-metadata-form"`
	for _, tt := range []struct {
		name, path, nextURL string
		editing             bool
	}{
		{name: "paper info", path: paperURL, nextURL: metadataURL + "/edit"},
		{name: "edit", path: metadataURL + "/edit", nextURL: metadataURL, editing: true},
		{name: "cancel", path: metadataURL, nextURL: metadataURL + "/edit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			body := rec.Body.String()
			if rec.Code != http.StatusOK ||
				!strings.Contains(body, `id="paper-metadata"`) ||
				!strings.Contains(body, `hx-get="`+tt.nextURL+`"`) ||
				!strings.Contains(body, `hx-target="closest #paper-metadata"`) ||
				!strings.Contains(body, `hx-swap="outerHTML"`) ||
				!strings.Contains(body, paper.Title) ||
				strings.Contains(body, form) != tt.editing ||
				strings.Contains(body, `id="paper-files"`) != (tt.path == paperURL) {
				t.Fatalf("unexpected response for %s, status %d: %s", tt.path, rec.Code, body)
			}
			if tt.editing {
				for _, input := range []string{
					`hx-patch="` + metadataURL + `"`,
					`name="authorCount" value="2"`,
					`name="authorIndex" value="1"`,
					"Add author",
					"Remove author",
					`name="nameFirst" value="Ada"`,
					`name="nameMiddle" value="Byron"`,
					`name="nameLast" value="Lovelace"`,
					`name="nameFirst" value="Grace"`,
					`name="nameMiddle" value=""`,
					`name="nameLast" value="Hopper"`,
				} {
					if !strings.Contains(body, input) {
						t.Errorf("edit response missing %s", input)
					}
				}
			} else {
				want := stored.CreatedAt.Local().Format("2006-01-02 15:04")
				if strings.Count(body, ">"+want+"</time>") != 2 {
					t.Errorf("expected two local timestamps of %q, got %s", want, body)
				}
			}
		})
	}

	newAuthor := paperDomain.Author{NameFirst: "Katherine", NameLast: "Johnson"}
	for _, tt := range []struct {
		name string
		form url.Values
		want []paperDomain.Author
	}{
		{
			name: "remove first author and append a new author",
			form: url.Values{
				"authorCount": {"2"}, "authorIndex": {"1", "", ""},
				"nameFirst": {"Grace", " Katherine ", ""}, "nameMiddle": {"", "", ""}, "nameLast": {"Hopper", "Johnson", ""},
			},
			want: []paperDomain.Author{paper.Authors[1], newAuthor},
		},
		{
			name: "remove all authors",
			form: url.Values{"authorCount": {"2"}},
		},
		{
			name: "add first author",
			form: url.Values{
				"authorCount": {"0"}, "authorIndex": {""},
				"nameFirst": {"Katherine"}, "nameMiddle": {""}, "nameLast": {"Johnson"},
			},
			want: []paperDomain.Author{newAuthor},
		},
	} {
		req := httptest.NewRequest(http.MethodPatch, metadataURL, strings.NewReader(tt.form.Encode()))
		req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: save response = %d %s", tt.name, rec.Code, rec.Body.String())
		}
		updated, err := repo.GetByUUID(t.Context(), paper.UUID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(updated.Authors, tt.want) {
			t.Fatalf("%s: saved authors = %+v, want %+v", tt.name, updated.Authors, tt.want)
		}
	}
}

func newTestStackService(papers ...paperDomain.Paper) *stackApp.StackService {
	repo := paperMemory.NewRepository()
	for _, paper := range papers {
		_, _ = repo.Save(context.Background(), paper)
	}
	paperService := paperApp.NewPaperService(repo, nil)
	return stackApp.NewStackService(stackMemory.NewRepository(paperService), paperService)
}

func newTestUserService(users ...userDomain.User) *userApplication.UserService {
	repo := userMemory.NewRepository()
	for _, user := range users {
		_, _ = repo.SaveIfNotExist(context.Background(), user)
	}

	return userApplication.NewUserService(repo)
}

func TestPageNameFromPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "root path",
			path: "/",
			want: "home",
		},
		{
			name: "empty path",
			path: "",
			want: "home",
		},
		{
			name: "single segment",
			path: "/papers",
			want: "papers",
		},
		{
			name: "nested path",
			path: "/stacks/my",
			want: "stacks/my",
		},
		{
			name: "trailing slash",
			path: "/stacks/",
			want: "stacks",
		},
		{
			name: "no leading slash",
			path: "settings",
			want: "settings",
		},
		{
			name: "no query param",
			path: "/stacks/my?sort=desc",
			want: "stacks/my",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := pageNameFromPath(tt.path)
			if got != tt.want {
				t.Fatalf("pageNameFromPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestHandleStacksDetailPageRedirectsToStacksPageWhenStackNotFoundHTMX(t *testing.T) {
	t.Parallel()

	handler := handleStacksDetailPage(
		testLogger(),
		testWebTemplate(t),
		"",
		newTestStackService(),
	)
	req := newStackDetailRequest(t, "00000000-0000-4000-8000-000000000000")
	req.Header.Set("HX-Request", "true")
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if got := rr.Header().Get("HX-Redirect"); got != stacksPageURL {
		t.Fatalf("HX-Redirect = %q, want %q", got, stacksPageURL)
	}
}

func TestHandleStacksDetailPageRedirectsToStacksPageWhenStackNotFound(t *testing.T) {
	t.Parallel()

	handler := handleStacksDetailPage(
		testLogger(),
		testWebTemplate(t),
		"",
		newTestStackService(),
	)
	req := newStackDetailRequest(t, "00000000-0000-4000-8000-000000000001")
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d; body: %s", rr.Code, http.StatusSeeOther, rr.Body.String())
	}
	if got := rr.Header().Get("Location"); got != stacksPageURL {
		t.Fatalf("Location = %q, want %q", got, stacksPageURL)
	}
}

func TestHandleStackPaperRemoveRemovesPaperAndNavigatesToDetail(t *testing.T) {
	t.Parallel()

	user := userDomain.NewUser("owner-paper-remove", "paper-remove@example.com")
	stack := stackDomain.NewStack("Paper Remove Stack", user)
	removedPaperUUID := "11111111-1111-4111-8111-111111111111"
	retainedPaperUUID := "22222222-2222-4222-8222-222222222222"
	stack.Papers = []paperDomain.Paper{
		{Owner: user, UUID: removedPaperUUID, Title: "Removed Paper"},
		{Owner: user, UUID: retainedPaperUUID, Title: "Retained Paper"},
	}
	stackService := newTestStackService(stack.Papers...)
	if err := stackService.Create(t.Context(), *stack); err != nil {
		t.Fatalf("seed stack: %v", err)
	}

	handler := handleStackPaperRemove(testLogger(), testWebTemplate(t), stackService)
	req := newStackPaperRemoveRequest(t, stack.UUID, removedPaperUUID, user.ExternalID, user.Email)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if got := rr.Header().Get("HX-Location"); got != "/stacks/"+stack.UUID {
		t.Fatalf("HX-Location = %q, want detail page redirect", got)
	}

	updated, err := stackService.GetByUUID(req.Context(), stack.UUID)
	if err != nil {
		t.Fatalf("GetByUUID() error = %v", err)
	}
	if len(updated.Papers) != 1 {
		t.Fatalf("updated papers length = %d, want 1", len(updated.Papers))
	}
	if updated.Papers[0].UUID != retainedPaperUUID {
		t.Fatalf("remaining paper UUID = %q, want %q", updated.Papers[0].UUID, retainedPaperUUID)
	}
}

func TestHandleStackCreateNavigatesToDetail(t *testing.T) {
	t.Parallel()

	user := userDomain.NewUser("owner-sidebar-create", "sidebar@example.com")
	stackService := newTestStackService()
	handler := handleStackCreate(testLogger(), testWebTemplate(t), newTestUserService(user), stackService)

	req := newSidebarStackCreateRequest(t, user.ExternalID, user.Email, "Sidebar Stack")
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", rr.Code, http.StatusCreated, rr.Body.String())
	}

	location := rr.Header().Get("HX-Location")
	if !strings.HasPrefix(location, "/stacks/") {
		t.Fatalf("HX-Location = %q, want /stacks/{uuid}", location)
	}

	uuid := strings.TrimPrefix(location, "/stacks/")
	created, err := stackService.GetByUUID(req.Context(), uuid)
	if err != nil {
		t.Fatalf("created stack not found by HX-Location UUID %q: %v", uuid, err)
	}
	if created.Name != "Sidebar Stack" {
		t.Fatalf("created stack name = %q, want %q", created.Name, "Sidebar Stack")
	}
	if created.Owner != user {
		t.Fatalf("created stack owner = %#v, want %#v", created.Owner, user)
	}
}

func newSidebarStackCreateRequest(t *testing.T, userID string, email string, name string) *http.Request {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/stacks", strings.NewReader(url.Values{
		"name": {name},
	}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{
		UserID:  userID,
		Email:   email,
		IsValid: true,
	}))

	return req
}

func newStackDetailRequest(t *testing.T, stackUUID string) *http.Request {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/stacks/"+stackUUID, nil)
	req.SetPathValue("stackUUID", stackUUID)
	req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{
		UserID:  "owner-detail",
		Email:   "detail@example.com",
		IsValid: true,
	}))

	return req
}

func newStackPaperRemoveRequest(t *testing.T, stackUUID string, paperUUID string, userID string, email string) *http.Request {
	t.Helper()

	req := httptest.NewRequest(http.MethodDelete, "/stacks/"+stackUUID+"/papers/"+paperUUID, nil)
	req.Header.Set("HX-Request", "true")
	req.SetPathValue("stackUUID", stackUUID)
	req.SetPathValue("paperUUID", paperUUID)
	req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{
		UserID:  userID,
		Email:   email,
		IsValid: true,
	}))

	return req
}

func testWebTemplate(t *testing.T) *template.Template {
	t.Helper()

	templateFiles, err := templateFiles(content)
	if err != nil {
		t.Fatalf("list templates: %v", err)
	}

	tmpl, err := template.New("").Funcs(webTemplateFuncs).ParseFS(content, templateFiles...)
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}

	return tmpl
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestStackPaperEditPermissions(t *testing.T) {
	const stackID = "22222222-2222-4222-8222-222222222222"
	const paperID = "11111111-1111-4111-8111-111111111111"
	papers := viewerPaperService(t)
	mux := http.NewServeMux()
	if err := AddRoute(mux, config.Config{}, testLogger(), papers, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	path := "/stacks/" + stackID + "/papers/" + paperID
	for _, tc := range []struct {
		method, path, user string
		want               int
	}{
		{"GET", path, "other", 403},
		{"GET", path + "/metadata", "other", 403},
		{"GET", path + "/metadata/edit", "other", 403},
		{"PATCH", path + "/metadata", "", 303},
		{"PATCH", path + "/metadata", "other", 403},
		{"GET", path + "/metadata/edit", "owner", 200},
		{"PUT", path + "/pdf", "", 303},
		{"DELETE", path + "/pdf", "", 303},
		{"GET", "/papers/" + paperID + "/pdf/viewer", "other", 403},
		{"GET", "/papers/" + paperID + "/pdf/extracted/viewer", "other", 403},
		{"POST", "/papers/" + paperID + "/pdf/extracted", "other", 403},
		{"GET", "/papers/" + paperID + "/pdf/extracted/viewer/content", "owner", 404},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.user != "" {
			req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: tc.user}))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s as %q: got %d, want %d", tc.method, tc.path, tc.user, rec.Code, tc.want)
		}
	}
}
