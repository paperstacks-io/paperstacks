package pdfextractor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"testing"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
)

type mockSyncStore struct {
	objects map[string][]byte
	err     error
}

func (m *mockSyncStore) Get(_ context.Context, key string) (*objectstorage.Object, error) {
	if m.err != nil {
		return nil, m.err
	}
	data, ok := m.objects[key]
	if !ok {
		return nil, objectstorage.ErrObjectNotFound
	}
	return &objectstorage.Object{
		Body: io.NopCloser(bytes.NewReader(data)),
		Info: objectstorage.ObjectInfo{Key: key, Size: int64(len(data))},
	}, nil
}

func (m *mockSyncStore) Put(_ context.Context, input objectstorage.PutObjectInput) (objectstorage.ObjectInfo, error) {
	if m.err != nil {
		return objectstorage.ObjectInfo{}, m.err
	}
	data, err := io.ReadAll(input.Body)
	if err != nil {
		return objectstorage.ObjectInfo{}, err
	}
	m.objects[input.Key] = data
	return objectstorage.ObjectInfo{
		Key:         input.Key,
		Size:        input.Size,
		ContentType: input.ContentType,
	}, nil
}

func (m *mockSyncStore) Walk(_ context.Context, prefix string, fn func(key string) error) error {
	if m.err != nil {
		return m.err
	}
	var keys []string
	for k := range m.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := fn(k); err != nil {
			return err
		}
	}
	return nil
}

type mockExtractor struct {
	xml []byte
	err error
}

func (m *mockExtractor) ExtractFulltext(_ context.Context, pdf io.Reader) ([]byte, error) {
	if _, err := io.ReadAll(pdf); err != nil {
		return nil, err
	}
	if m.err != nil {
		return nil, m.err
	}
	return m.xml, nil
}

type conditionalExtractor struct{}

func (conditionalExtractor) ExtractFulltext(_ context.Context, pdf io.Reader) ([]byte, error) {
	data, err := io.ReadAll(pdf)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, ErrInvalidPDF
	}
	return []byte("<TEI>ok</TEI>"), nil
}

func TestSync(t *testing.T) {
	t.Parallel()

	store := &mockSyncStore{
		objects: map[string][]byte{
			"papers/01-existing/fulltext.tei.xml":    []byte("<TEI>existing</TEI>"),
			"papers/01-existing/metadata.json":       []byte("{}"),
			"papers/01-existing/upload.pdf":          []byte("%PDF-1.4\n1"),
			"papers/02-missing/upload.pdf":           []byte("%PDF-1.4\n2"),
			"papers/03-ignored/attachment.pdf":       []byte("%PDF-1.4\n3"),
			"papers/03-ignored/nested/upload.pdf":    []byte("%PDF-1.4\n3n"),
			"papers/04-orphan/fulltext.tei.xml":      []byte("<TEI>orphan</TEI>"),
			"papers/05-last/nested/fulltext.tei.xml": []byte("<TEI>nested</TEI>"),
			"papers/05-last/upload.pdf":              []byte("%PDF-1.4\n5"),
			"pdf/legacy.pdf":                         []byte("%PDF-1.4\nlegacy"),
			"other/ignored-by-prefix/upload.pdf":     []byte("%PDF-1.4\nother"),
		},
	}
	extractor := &mockExtractor{xml: []byte("<TEI>synced</TEI>")}

	initialCount := len(store.objects)
	if err := Sync(context.Background(), store, extractor, "papers/", nil); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}

	for _, wantXML := range []string{
		"papers/02-missing/fulltext.tei.xml",
		"papers/05-last/fulltext.tei.xml",
	} {
		got, ok := store.objects[wantXML]
		if !ok {
			t.Fatalf("expected %q to be created", wantXML)
		}
		if string(got) != "<TEI>synced</TEI>" {
			t.Fatalf("%s body = %q, want %q", wantXML, string(got), "<TEI>synced</TEI>")
		}
	}

	if got := string(store.objects["papers/01-existing/fulltext.tei.xml"]); got != "<TEI>existing</TEI>" {
		t.Fatalf("existing XML was overwritten: %q", got)
	}
	if got := len(store.objects) - initialCount; got != 2 {
		t.Fatalf("created %d XML objects, want 2", got)
	}
}

func TestSyncContinuesOnSingleError(t *testing.T) {
	t.Parallel()

	store := &mockSyncStore{
		objects: map[string][]byte{
			"papers/1-bad/upload.pdf":  []byte("corrupt"),
			"papers/2-good/upload.pdf": []byte("%PDF-1.4\ngood"),
		},
	}

	if err := Sync(context.Background(), store, conditionalExtractor{}, "papers/", nil); err != nil {
		t.Fatalf("Sync() error = %v, want nil", err)
	}

	if _, ok := store.objects["papers/1-bad/fulltext.tei.xml"]; ok {
		t.Fatal("did not expect XML for failing PDF")
	}
	if _, ok := store.objects["papers/2-good/fulltext.tei.xml"]; !ok {
		t.Fatal("expected XML for the valid PDF after the extraction error")
	}
}

func TestSyncStopsOnContextCancel(t *testing.T) {
	t.Parallel()

	store := &mockSyncStore{
		objects: map[string][]byte{
			"papers/1/upload.pdf": []byte("%PDF-1.4"),
		},
	}
	extractor := &mockExtractor{xml: []byte("<TEI/>")}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := Sync(ctx, store, extractor, "papers/", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sync() error = %v, want %v", err, context.Canceled)
	}
}
