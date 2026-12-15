package application

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	"github.com/paperstacks.io/paperstacks/internal/paper/domain"
	paperMemory "github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	userDomain "github.com/paperstacks.io/paperstacks/internal/user/domain"
)

type storedPDF struct {
	body []byte
	info objectstorage.ObjectInfo
}

type mockObjectStorage struct {
	objects  map[string]storedPDF
	err      error
	onPut    func() error
	onDelete func(string) error
}

func (m mockObjectStorage) Put(ctx context.Context, input objectstorage.PutObjectInput) (objectstorage.ObjectInfo, error) {
	if m.err != nil {
		return objectstorage.ObjectInfo{}, m.err
	}
	data, err := io.ReadAll(input.Body)
	if err != nil {
		return objectstorage.ObjectInfo{}, err
	}
	info := objectstorage.ObjectInfo{
		Key:         input.Key,
		Size:        input.Size,
		ContentType: input.ContentType,
		Metadata:    input.Metadata,
	}
	m.objects[input.Key] = storedPDF{body: data, info: info}
	if m.onPut != nil {
		if err := m.onPut(); err != nil {
			return objectstorage.ObjectInfo{}, err
		}
	}
	return info, nil
}

func (m mockObjectStorage) Get(ctx context.Context, key string) (*objectstorage.Object, error) {
	if m.err != nil {
		return nil, m.err
	}
	data, ok := m.objects[key]
	if !ok {
		return nil, objectstorage.ErrObjectNotFound
	}
	return &objectstorage.Object{Body: io.NopCloser(bytes.NewReader(data.body)), Info: data.info}, nil
}

func (m mockObjectStorage) Delete(ctx context.Context, key string) error {
	if m.onDelete != nil {
		if err := m.onDelete(key); err != nil {
			return err
		}
	}
	if m.err != nil {
		return m.err
	}
	delete(m.objects, key)
	return nil
}

func (m mockObjectStorage) Exists(ctx context.Context, key string) (bool, error) {
	_, ok := m.objects[key]
	return ok, m.err
}

func setupPDFTestService(t *testing.T) (*PaperService, *paperMemory.Repository) {
	t.Helper()
	paperRepo := paperMemory.NewRepository()
	return NewPaperService(paperRepo, mockObjectStorage{objects: make(map[string]storedPDF)}), paperRepo
}

func TestUploadPDFCleansUpDerivatives(t *testing.T) {
	const paperUUID = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"
	const annotationKey, teiKey = "archive/annotated.pdf", "archive/fulltext.tei.xml"
	annotationErr := errors.New("annotation deletion failed")
	teiErr := errors.New("TEI deletion failed")
	for _, tt := range []struct {
		name                  string
		annotation, tei       bool
		missingObjects        bool
		annotationErr, teiErr error
	}{
		{name: "no derivatives"},
		{name: "annotation only", annotation: true},
		{name: "TEI only", tei: true},
		{name: "both derivatives", annotation: true, tei: true},
		{name: "missing objects clear references", annotation: true, tei: true, missingObjects: true},
		{name: "annotation failure still deletes TEI", annotation: true, tei: true, annotationErr: annotationErr},
		{name: "TEI failure still deletes annotation", annotation: true, tei: true, teiErr: teiErr},
		{name: "both failures are reported", annotation: true, tei: true, annotationErr: annotationErr, teiErr: teiErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := paperMemory.NewRepository()
			paper := domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, Title: "Keep title", StorageKeyPDF: "papers/" + paperUUID + "/upload.pdf"}
			objects := map[string]storedPDF{paper.StorageKeyPDF: {body: []byte("old PDF")}}
			if tt.annotation {
				paper.StorageKeyAnnotatedPDF = annotationKey
				objects[annotationKey] = storedPDF{}
			}
			if tt.tei {
				paper.StorageKeyFulltextTEI = teiKey
				objects[teiKey] = storedPDF{}
			}
			if tt.missingObjects {
				delete(objects, annotationKey)
				delete(objects, teiKey)
			}
			if _, err := repo.Save(ctx, paper); err != nil {
				t.Fatal(err)
			}
			var deleted []string
			store := mockObjectStorage{objects: objects, onDelete: func(key string) error {
				deleted = append(deleted, key)
				if tt.missingObjects {
					return objectstorage.ErrObjectNotFound
				}
				if key == annotationKey {
					return tt.annotationErr
				}
				return tt.teiErr
			}}
			service := NewPaperService(repo, store)
			key, err := service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{PaperUUID: paperUUID, File: bytes.NewBufferString("%PDF-1.4\nnew PDF")})
			if key != paper.StorageKeyPDF || (err != nil) != (tt.annotationErr != nil || tt.teiErr != nil) {
				t.Fatalf("UploadPDF = %q, %v", key, err)
			}
			for _, wantErr := range []error{tt.annotationErr, tt.teiErr} {
				if wantErr != nil && !errors.Is(err, wantErr) {
					t.Fatalf("error %v does not wrap %v", err, wantErr)
				}
			}
			wantDeletes := 0
			if tt.annotation {
				wantDeletes++
			}
			if tt.tei {
				wantDeletes++
			}
			if len(deleted) != wantDeletes {
				t.Fatalf("delete calls = %v, want %d", deleted, wantDeletes)
			}
			got, err := repo.GetByUUID(ctx, paperUUID)
			if err != nil {
				t.Fatal(err)
			}
			if tt.annotationErr == nil {
				paper.StorageKeyAnnotatedPDF = ""
			}
			if tt.teiErr == nil {
				paper.StorageKeyFulltextTEI = ""
			}
			paper.CreatedAt, paper.UpdatedAt = got.CreatedAt, got.UpdatedAt
			if !reflect.DeepEqual(got, paper) {
				t.Fatalf("paper = %#v, want %#v", got, paper)
			}
			for objectKey, wantExists := range map[string]bool{annotationKey: tt.annotationErr != nil, teiKey: tt.teiErr != nil, key: true} {
				if _, exists := objects[objectKey]; exists != wantExists {
					t.Fatalf("object %q exists = %v, want %v", objectKey, exists, wantExists)
				}
			}
			if string(objects[key].body) != "%PDF-1.4\nnew PDF" {
				t.Fatal("replacement PDF was not preserved")
			}
		})
	}
}

func TestUploadPDFSuccess(t *testing.T) {
	service, paperRepo := setupPDFTestService(t)
	const paperUUID = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"

	ctx := context.Background()

	_, err := paperRepo.Save(ctx, domain.Paper{
		Owner: userDomain.User{ExternalID: "owner"},
		UUID:  paperUUID,
		DOI:   "10.1000/test-paper",
		Title: "Test Paper",
	})
	if err != nil {
		t.Fatalf("failed to save paper: %v", err)
	}

	pdfContent := []byte("%PDF-1.4\ncontent")
	r := bytes.NewReader(pdfContent)

	opts := domain.UploadPDFOptions{
		PaperUUID: paperUUID,
		FileName:  "  test_document.pdf  ",
		File:      r,
		Size:      int64(len(pdfContent)),
	}

	storageKey, err := service.UploadPDF(ctx, "owner", opts)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if storageKey != "papers/"+paperUUID+"/upload.pdf" {
		t.Errorf("unexpected storage key: %s", storageKey)
	}
	paper, err := paperRepo.GetByUUID(ctx, paperUUID)
	if err != nil {
		t.Fatal(err)
	}
	if paper.StorageKeyPDF != storageKey {
		t.Errorf("stored StorageKeyPDF = %q, want %q", paper.StorageKeyPDF, storageKey)
	}

	object, err := service.OpenStorageFile(ctx, storageKey)
	if err != nil {
		t.Fatal(err)
	}
	defer object.Body.Close()
	if got := object.FileName; got != opts.FileName {
		t.Fatalf("stored filename = %q, want %q", got, opts.FileName)
	}
	if object.ContentType != domain.PDFContentType {
		t.Fatalf("content type = %q, want %q", object.ContentType, domain.PDFContentType)
	}
	if object.Size != int64(len(pdfContent)) {
		t.Fatalf("size = %d, want %d", object.Size, len(pdfContent))
	}
	content, err := io.ReadAll(object.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(content, pdfContent) {
		t.Fatalf("stored content = %q, want %q", content, pdfContent)
	}
}

func TestAnnotatedPDFAttachment(t *testing.T) {
	for _, tc := range []struct {
		name        string
		hasOriginal bool
	}{
		{name: "with original PDF", hasOriginal: true},
		{name: "annotated PDF only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, repo := setupPDFTestService(t)
			ctx := t.Context()
			const uuid = "annotated-paper"
			const originalKey = "papers/" + uuid + "/upload.pdf"
			const annotatedKey = "papers/" + uuid + "/annotated.pdf"
			if _, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: uuid}); err != nil {
				t.Fatal(err)
			}
			wantOriginal := ""
			if tc.hasOriginal {
				var err error
				wantOriginal, err = service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{
					PaperUUID: uuid, File: bytes.NewBufferString("%PDF-1.4\noriginal"),
				})
				if err != nil || wantOriginal != originalKey {
					t.Fatalf("UploadPDF = %q, %v; want %q", wantOriginal, err, originalKey)
				}
			}
			key, err := service.UploadAnnotatedPDF(ctx, "owner", domain.UploadPDFOptions{
				PaperUUID: uuid, File: bytes.NewBufferString("%PDF-1.4\nannotated"),
			})
			if err != nil || key != annotatedKey {
				t.Fatalf("UploadAnnotatedPDF = %q, %v; want %q", key, err, annotatedKey)
			}
			paper, err := repo.GetByUUID(ctx, uuid)
			if err != nil || paper.StorageKeyPDF != wantOriginal || paper.StorageKeyAnnotatedPDF != key {
				t.Fatalf("PDF attachment keys = %q, %q, error = %v; want %q, %q", paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, err, wantOriginal, key)
			}
			if exists, err := service.PDFExists(ctx, annotatedKey); err != nil || !exists {
				t.Fatalf("annotated PDF exists before deletion = %v, error = %v", exists, err)
			}
			if tc.hasOriginal {
				err = service.DeletePDF(ctx, "owner", uuid)
			} else {
				err = service.DeleteAnnotatedPDF(ctx, "owner", uuid)
			}
			if err != nil {
				t.Fatal(err)
			}
			paper, err = repo.GetByUUID(ctx, uuid)
			if err != nil || paper.StorageKeyPDF != "" || paper.StorageKeyAnnotatedPDF != "" {
				t.Fatalf("PDF attachment keys after deletion = %q, %q, error = %v", paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, err)
			}
			if exists, err := service.PDFExists(ctx, originalKey); err != nil || exists {
				t.Fatalf("original PDF exists = %v, error = %v", exists, err)
			}
			if exists, err := service.PDFExists(ctx, annotatedKey); err != nil || exists {
				t.Fatalf("annotated PDF exists after deletion = %v, error = %v", exists, err)
			}
		})
	}
}

func TestDeleteAnnotatedPDFPreservesOriginal(t *testing.T) {
	ctx := t.Context()
	const uuid = "annotated-paper"
	const originalKey = "original.pdf"
	const annotatedKey = "annotated.pdf"
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(ctx, domain.Paper{
		Owner: userDomain.User{ExternalID: "owner"},
		UUID:  uuid, StorageKeyPDF: originalKey, StorageKeyAnnotatedPDF: annotatedKey,
	}); err != nil {
		t.Fatal(err)
	}
	objects := map[string]storedPDF{originalKey: {}, annotatedKey: {}}
	service := NewPaperService(repo, mockObjectStorage{objects: objects})

	if err := service.DeleteAnnotatedPDF(ctx, "owner", uuid); err != nil {
		t.Fatal(err)
	}
	paper, err := repo.GetByUUID(ctx, uuid)
	if err != nil || paper.StorageKeyPDF != originalKey || paper.StorageKeyAnnotatedPDF != "" {
		t.Fatalf("PDF attachment keys after deletion = %q, %q, error = %v", paper.StorageKeyPDF, paper.StorageKeyAnnotatedPDF, err)
	}
	if _, exists := objects[originalKey]; !exists {
		t.Fatal("original PDF was deleted")
	}
	if _, exists := objects[annotatedKey]; exists {
		t.Fatal("annotated PDF still exists")
	}
}

func TestUploadPDFPreservesInterveningEdits(t *testing.T) {
	ctx := context.Background()
	repo := paperMemory.NewRepository()
	const uuid = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"
	saved, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: uuid, DOI: "10.1000/test", Title: "Original"})
	if err != nil {
		t.Fatal(err)
	}
	edited := domain.Paper{
		UUID: uuid, DOI: "10.1000/test", Title: "Edited during upload",
		Authors:  []domain.Author{{NameLast: "New Author"}},
		Metadata: domain.Metadata{Publisher: "New Publisher"},
	}
	service := NewPaperService(repo, mockObjectStorage{
		objects: make(map[string]storedPDF),
		onPut:   func() error { return repo.Update(ctx, "owner", uuid, edited) },
	})
	key, err := service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{PaperUUID: uuid, File: bytes.NewBufferString("%PDF-1.4\ncontent")})
	if err != nil {
		t.Fatal(err)
	}
	edited.StorageKeyPDF = key
	got, err := repo.GetByUUID(ctx, uuid)
	edited.Owner = saved.Owner
	edited.CreatedAt = saved.CreatedAt
	edited.UpdatedAt = got.UpdatedAt
	if err != nil || !reflect.DeepEqual(got, edited) {
		t.Fatalf("paper after upload = %#v, %v; want %#v", got, err, edited)
	}
	if err := service.DeletePDF(ctx, "owner", " "+uuid+" "); err != nil {
		t.Fatal(err)
	}
	edited.StorageKeyPDF = ""
	got, err = repo.GetByUUID(ctx, uuid)
	edited.UpdatedAt = got.UpdatedAt
	if err != nil || !reflect.DeepEqual(got, edited) {
		t.Fatalf("paper after removal = %#v, %v; want %#v", got, err, edited)
	}
	if exists, err := service.PDFExists(ctx, key); err != nil || exists {
		t.Fatalf("original PDF exists after deletion = %v, error = %v", exists, err)
	}
}

func TestUploadPDFPaperDeletedDuringUpload(t *testing.T) {
	ctx := context.Background()
	repo := paperMemory.NewRepository()
	const uuid = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"
	if _, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: uuid}); err != nil {
		t.Fatal(err)
	}
	service := NewPaperService(repo, mockObjectStorage{
		objects: make(map[string]storedPDF),
		onPut:   func() error { return repo.Delete(ctx, "owner", uuid) },
	})
	key, err := service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{PaperUUID: uuid, File: bytes.NewBufferString("%PDF-1.4\ncontent")})
	if key != "" || !errors.Is(err, domain.ErrPaperNotFound) {
		t.Fatalf("UploadPDF = %q, %v; want empty key and ErrPaperNotFound", key, err)
	}
}

func TestAttachPDF(t *testing.T) {
	service, repo := setupPDFTestService(t)
	ctx := context.Background()
	const uuid = "a4b065f1-1b88-4f50-a7fe-1177f3489fcf"
	if _, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: uuid}); err != nil {
		t.Fatal(err)
	}
	if err := service.attachPDF(ctx, "owner", " "+uuid+" ", " archive/test.pdf "); err != nil {
		t.Fatal(err)
	}
	paper, err := repo.GetByUUID(ctx, uuid)
	if err != nil || paper.StorageKeyPDF != "archive/test.pdf" {
		t.Fatalf("attached key = %q, error = %v", paper.StorageKeyPDF, err)
	}
	if err := service.attachPDF(ctx, "owner", uuid, " "); !errors.Is(err, domain.ErrInvalidPaper) {
		t.Fatalf("attachPDF empty key error = %v, want ErrInvalidPaper", err)
	}
}

type detachFailingRepository struct {
	domain.Repository
	err error
}

func (r detachFailingRepository) DetachPDF(context.Context, string, string) error {
	return r.err
}

func TestDeletePDF(t *testing.T) {
	const key = "archive/custom.pdf"
	storageErr := errors.New("storage unavailable")
	detachErr := errors.New("database unavailable")
	for _, tc := range []struct {
		name          string
		key           string
		missingPaper  bool
		missingObject bool
		storageErr    error
		detachErr     error
		wantErr       error
	}{
		{name: "deletes recorded key", key: key},
		{name: "already missing object", key: key, missingObject: true},
		{name: "no attachment skips storage", storageErr: storageErr},
		{name: "missing paper", key: key, missingPaper: true, wantErr: domain.ErrPaperNotFound},
		{name: "storage failure preserves attachment", key: key, storageErr: storageErr, wantErr: storageErr},
		{name: "detach failure is reported", key: key, detachErr: detachErr, wantErr: detachErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			const uuid = "test-delete-paper"
			repo := paperMemory.NewRepository()
			original := domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: uuid, Title: "Keep title", StorageKeyPDF: tc.key}
			if !tc.missingPaper {
				var err error
				original, err = repo.Save(ctx, original)
				if err != nil {
					t.Fatal(err)
				}
			}
			objects := map[string]storedPDF{"unrelated.pdf": {}}
			if !tc.missingObject {
				objects[key] = storedPDF{}
			}
			var repository domain.Repository = repo
			if tc.detachErr != nil {
				repository = detachFailingRepository{Repository: repo, err: tc.detachErr}
			}
			service := NewPaperService(repository, mockObjectStorage{objects: objects, err: tc.storageErr})
			if err := service.DeletePDF(ctx, "owner", " "+uuid+" "); !errors.Is(err, tc.wantErr) {
				t.Fatalf("DeletePDF error = %v, want %v", err, tc.wantErr)
			}
			_, objectExists := objects[key]
			wantObject := !tc.missingObject && (tc.missingPaper || tc.key == "" || tc.storageErr != nil)
			if objectExists != wantObject {
				t.Fatalf("stored object exists = %v, want %v", objectExists, wantObject)
			}
			if _, ok := objects["unrelated.pdf"]; !ok {
				t.Fatal("deleted unrelated object")
			}
			if !tc.missingPaper {
				want := original
				got, err := repo.GetByUUID(ctx, uuid)
				if tc.wantErr == nil {
					want.StorageKeyPDF = ""
					if tc.key != "" {
						want.UpdatedAt = got.UpdatedAt
					}
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("paper after deletion = %#v, %v; want %#v", got, err, want)
				}
			}
		})
	}
}

func TestUploadPDFInvalidMagicBytes(t *testing.T) {
	service, paperRepo := setupPDFTestService(t)

	ctx := context.Background()

	_, _ = paperRepo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "paper-uuid-xyz"})

	invalidContent := []byte("NOTAPDF-1.4\ncontent")
	r := bytes.NewReader(invalidContent)

	opts := domain.UploadPDFOptions{
		PaperUUID: "paper-uuid-xyz",
		FileName:  "test.pdf",
		File:      r,
		Size:      int64(len(invalidContent)),
	}

	_, err := service.UploadPDF(ctx, "owner", opts)
	if !errors.Is(err, domain.ErrInvalidFileType) {
		t.Errorf("expected ErrInvalidFileType, got: %v", err)
	}
}

func TestUploadPDFActualStreamExceedsLimit(t *testing.T) {
	service, paperRepo := setupPDFTestService(t)

	ctx := context.Background()

	_, _ = paperRepo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "paper-uuid-xyz"})

	const sizeExceedingLimit = 11 * 1024 * 1024
	header := []byte("%PDF-1.4\n")
	infiniteReader := io.MultiReader(
		bytes.NewReader(header),
		io.LimitReader(infiniteZeroReader{}, sizeExceedingLimit),
	)

	opts := domain.UploadPDFOptions{
		PaperUUID: "paper-uuid-xyz",
		FileName:  "test.pdf",
		File:      infiniteReader,
		Size:      0,
	}

	_, err := service.UploadPDF(ctx, "owner", opts)
	if !errors.Is(err, domain.ErrFileSizeExceeded) {
		t.Errorf("expected ErrFileSizeExceeded, got: %v", err)
	}
}

func TestUploadPDFPaperDoesNotExist(t *testing.T) {
	service, _ := setupPDFTestService(t)

	ctx := context.Background()

	pdfContent := []byte("%PDF-1.4\ncontent")
	r := bytes.NewReader(pdfContent)

	opts := domain.UploadPDFOptions{
		PaperUUID: "non-existent-paper-uuid",
		FileName:  "test.pdf",
		File:      r,
		Size:      int64(len(pdfContent)),
	}

	_, err := service.UploadPDF(ctx, "owner", opts)
	if !errors.Is(err, domain.ErrPaperNotFound) {
		t.Errorf("expected ErrPaperNotFound, got: %v", err)
	}
}

type infiniteZeroReader struct{}

func TestPDFsAreStoredByPaperUUID(t *testing.T) {
	service, repo := setupPDFTestService(t)
	ctx := context.Background()
	paperUUIDs := []string{"a4b065f1-1b88-4f50-a7fe-1177f3489fcf", "a4b065f1-1b88-4f50-a7fe-1177f3489fd0"}
	for _, paperUUID := range paperUUIDs {
		if _, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: paperUUID, DOI: "10.1000/" + paperUUID, Title: "Test Paper"}); err != nil {
			t.Fatal(err)
		}
		if exists, err := service.PDFExists(ctx, "papers/"+paperUUID+"/upload.pdf"); err != nil || exists {
			t.Fatalf("PDFExists before upload = %v, %v", exists, err)
		}
		content := "%PDF-1.4\n" + paperUUID
		storageKey, err := service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{
			PaperUUID: paperUUID,
			FileName:  "main.pdf", File: bytes.NewBufferString(content),
		})
		if err != nil {
			t.Fatal(err)
		}
		if storageKey != "papers/"+paperUUID+"/upload.pdf" {
			t.Fatalf("unexpected storage key: %s", storageKey)
		}
	}
	for _, paperUUID := range paperUUIDs {
		storageKey := "papers/" + paperUUID + "/upload.pdf"
		if exists, err := service.PDFExists(ctx, storageKey); err != nil || !exists {
			t.Fatalf("PDFExists after upload = %v, %v", exists, err)
		}
		object, err := service.OpenStorageFile(ctx, storageKey)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(object.Body)
		object.Body.Close()
		if err != nil || string(content) != "%PDF-1.4\n"+paperUUID {
			t.Fatalf("downloaded content = %q, error = %v", content, err)
		}
	}
}

func TestOpenStorageFileFallsBackToStorageKey(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata map[string]string
	}{
		{name: "no metadata"},
		{name: "missing filename", metadata: map[string]string{"other": "value"}},
		{name: "empty filename", metadata: map[string]string{"filename": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const key = "archive/custom.pdf"
			service := NewPaperService(nil, mockObjectStorage{objects: map[string]storedPDF{
				key: {info: objectstorage.ObjectInfo{Metadata: tc.metadata}},
			}})
			file, err := service.OpenStorageFile(context.Background(), key)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Body.Close()
			if file.FileName != key {
				t.Fatalf("filename = %q, want %q", file.FileName, key)
			}
		})
	}
}

func TestPDFExistsUsesStorageKey(t *testing.T) {
	service := NewPaperService(nil, mockObjectStorage{objects: map[string]storedPDF{
		"archive/custom.pdf": {},
	}})
	ctx := context.Background()
	if exists, err := service.PDFExists(ctx, "archive/custom.pdf"); err != nil || !exists {
		t.Fatalf("PDFExists for existing key = %v, %v", exists, err)
	}
	if exists, err := service.PDFExists(ctx, "archive/missing.pdf"); err != nil || exists {
		t.Fatalf("PDFExists for missing key = %v, %v", exists, err)
	}
}

func TestPDFStorageErrors(t *testing.T) {
	ctx := context.Background()
	repo := paperMemory.NewRepository()
	if _, err := repo.Save(ctx, domain.Paper{Owner: userDomain.User{ExternalID: "owner"}, UUID: "paper-one"}); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("storage unavailable")
	service := NewPaperService(repo, mockObjectStorage{err: wantErr})
	if _, err := service.UploadPDF(ctx, "owner", domain.UploadPDFOptions{
		PaperUUID: "paper-one", FileName: "main.pdf",
		File: bytes.NewBufferString("%PDF-1.4\ncontent"),
	}); !errors.Is(err, wantErr) {
		t.Fatalf("UploadPDF error = %v, want %v", err, wantErr)
	}
	if _, err := service.OpenStorageFile(ctx, "paper-one"); !errors.Is(err, wantErr) {
		t.Fatalf("OpenStorageFile error = %v, want %v", err, wantErr)
	}
	if _, err := service.PDFExists(ctx, "pdf/paper-one.pdf"); !errors.Is(err, wantErr) {
		t.Fatalf("PDFExists error = %v, want %v", err, wantErr)
	}
}

func (infiniteZeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func (m mockObjectStorage) DeletePrefix(ctx context.Context, prefix string) error {
	for key := range m.objects {
		if strings.HasPrefix(key, prefix) {
			if err := m.Delete(ctx, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestNonOwnerCannotMutatePaperOrFiles(t *testing.T) {
	ctx := t.Context()
	repo := paperMemory.NewRepository()
	original, err := repo.Save(ctx, domain.Paper{UUID: "11111111-1111-4111-8111-111111111111", Owner: userDomain.User{ExternalID: "owner"}, Title: "Original", DOI: "10.1/test", StorageKeyPDF: "original.pdf", StorageKeyAnnotatedPDF: "notes.pdf", StorageKeyFulltextTEI: "paper.xml"})
	if err != nil {
		t.Fatal(err)
	}
	store := mockObjectStorage{onPut: func() error { t.Fatal("unexpected upload"); return nil }, onDelete: func(string) error { t.Fatal("unexpected deletion"); return nil }}
	service := NewPaperServiceWithExtras(repo, store, testTEIExtractor(func(context.Context, io.Reader) ([]byte, error) { t.Fatal("unexpected extraction"); return nil, nil }))
	id := original.UUID
	for _, actor := range []string{"other", "", "OWNER", " "} {
		changed := original
		changed.Owner.ExternalID = actor
		changed.Title = "Changed"
		opts := domain.UploadPDFOptions{PaperUUID: id, File: strings.NewReader("%PDF-1.4")}
		_, upload := service.UploadPDF(ctx, actor, opts)
		_, annotate := service.UploadAnnotatedPDF(ctx, actor, opts)
		_, extract := service.ExtractFulltextTEI(ctx, actor, id)
		for name, err := range map[string]error{"update": service.Update(ctx, actor, id, changed), "delete": service.Delete(ctx, actor, id), "upload": upload, "annotate": annotate, "extract": extract, "remove PDF": service.DeletePDF(ctx, actor, id), "remove annotations": service.DeleteAnnotatedPDF(ctx, actor, id), "remove TEI": service.DeleteFulltextTEI(ctx, actor, id)} {
			if !errors.Is(err, domain.ErrPaperForbidden) {
				t.Errorf("%s by %q: %v", name, actor, err)
			}
		}
	}
	if got, err := repo.GetByUUID(ctx, id); err != nil || !reflect.DeepEqual(got, original) {
		t.Fatalf("paper changed: %+v, %v", got, err)
	}
}
