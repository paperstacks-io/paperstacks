package web

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperDomain "github.com/paperstacks.io/paperstacks/internal/paper/domain"
	paperMemory "github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
)

type regeneratingTEITestStore struct {
	objectstorage.Store
	objects    map[string]string
	teiReadErr error
}

func (s *regeneratingTEITestStore) Get(_ context.Context, key string) (*objectstorage.Object, error) {
	if key != "original.pdf" && s.teiReadErr != nil {
		return nil, s.teiReadErr
	}
	data, ok := s.objects[key]
	if !ok {
		return nil, fmt.Errorf("get: %w", objectstorage.ErrObjectNotFound)
	}
	return &objectstorage.Object{Body: io.NopCloser(strings.NewReader(data))}, nil
}

func (s *regeneratingTEITestStore) Put(_ context.Context, input objectstorage.PutObjectInput) (objectstorage.ObjectInfo, error) {
	data, err := io.ReadAll(input.Body)
	if err == nil {
		s.objects[input.Key] = string(data)
	}
	return objectstorage.ObjectInfo{}, err
}

type handlerTEIExtractor func(context.Context, io.Reader) ([]byte, error)

func (f handlerTEIExtractor) ExtractFulltext(ctx context.Context, r io.Reader) ([]byte, error) {
	return f(ctx, r)
}

func TestPaperPDFExtractedContentRegeneration(t *testing.T) {
	const paperUUID = "11111111-1111-4111-8111-111111111111"
	const newKey = "papers/" + paperUUID + "/fulltext.tei.xml"
	const xml = `<TEI xmlns="http://www.tei-c.org/ns/1.0"><teiHeader><fileDesc><titleStmt><title>Recovered</title></titleStmt></fileDesc></teiHeader></TEI>`
	for _, tc := range []struct {
		name                                        string
		noKey, existingTEI, noOriginal, unavailable bool
		readErr, extractErr                         error
		wantStatus, wantExtractions                 int
	}{
		{name: "missing object regenerates", wantStatus: 200, wantExtractions: 1},
		{name: "empty key extracts", noKey: true, wantStatus: 200, wantExtractions: 1},
		{name: "existing TEI is reused", existingTEI: true, wantStatus: 200},
		{name: "other storage errors do not extract", readErr: errors.New("permission denied"), wantStatus: 500},
		{name: "missing original reference", noOriginal: true, wantStatus: 404},
		{name: "extraction unavailable", unavailable: true, wantStatus: 503},
		{name: "extraction fails", extractErr: errors.New("GROBID unavailable"), wantStatus: 500, wantExtractions: 1},
		{name: "still missing after extraction does not loop", readErr: objectstorage.ErrObjectNotFound, wantStatus: 500, wantExtractions: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := paperMemory.NewRepository()
			paper := paperDomain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, StorageKeyPDF: "original.pdf", StorageKeyFulltextTEI: "archive/missing.xml"}
			if tc.noKey {
				paper.StorageKeyFulltextTEI = ""
			}
			if tc.noOriginal {
				paper.StorageKeyPDF = ""
			}
			if _, err := repo.Save(t.Context(), paper); err != nil {
				t.Fatal(err)
			}
			store := &regeneratingTEITestStore{objects: map[string]string{"original.pdf": "%PDF-1.4 original"}, teiReadErr: tc.readErr}
			if tc.existingTEI {
				store.objects[paper.StorageKeyFulltextTEI] = xml
			}
			calls := 0
			var extractor pdfextractor.Extractor = handlerTEIExtractor(func(_ context.Context, r io.Reader) ([]byte, error) {
				calls++
				pdf, err := io.ReadAll(r)
				if err != nil || string(pdf) != "%PDF-1.4 original" {
					t.Fatalf("extractor received %q, %v", pdf, err)
				}
				return []byte(xml), tc.extractErr
			})
			if tc.unavailable {
				extractor = nil
			}
			service := paperApp.NewPaperServiceWithExtras(repo, store, extractor)
			tmpl := template.Must(template.New("papers/partials/pdf-extracted-content").Parse("{{ .Header }}"))
			req := httptest.NewRequest(http.MethodPost, "/content", nil)
			req = req.WithContext(commonauth.ContextWithSession(req.Context(), &commonauth.Session{IsValid: true, UserID: "owner"}))
			req.SetPathValue("paperUUID", paperUUID)
			rec := httptest.NewRecorder()
			handlePaperPDFExtractedContent(tmpl, service).ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus || calls != tc.wantExtractions {
				t.Fatalf("status = %d, extractions = %d, body = %q; want %d, %d", rec.Code, calls, rec.Body.String(), tc.wantStatus, tc.wantExtractions)
			}
			if rec.Code == http.StatusOK {
				if !strings.Contains(rec.Body.String(), "Recovered") {
					t.Fatalf("body = %q", rec.Body.String())
				}
				got, err := repo.GetByUUID(t.Context(), paperUUID)
				wantKey := paper.StorageKeyFulltextTEI
				if tc.wantExtractions > 0 {
					wantKey = newKey
				}
				if err != nil || got.StorageKeyFulltextTEI != wantKey || got.StorageKeyPDF != paper.StorageKeyPDF {
					t.Fatalf("paper = %#v, error = %v", got, err)
				}
			}
		})
	}
}
