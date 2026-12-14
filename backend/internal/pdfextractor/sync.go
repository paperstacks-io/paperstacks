package pdfextractor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
)

const xmlContentType = "application/xml"
const uploadPDFName = "upload.pdf"
const fulltextXMLName = "fulltext.tei.xml"

// SyncStore is the subset of object storage operations required by Sync.
// It is satisfied by *objectstorage.S3Store.
type SyncStore interface {
	Get(ctx context.Context, key string) (*objectstorage.Object, error)
	Put(ctx context.Context, input objectstorage.PutObjectInput) (objectstorage.ObjectInfo, error)
	Walk(ctx context.Context, prefix string, fn func(key string) error) error
}

// Sync walks the configured object storage prefix in lexicographical order
// and extracts XML for each paper upload without a sibling fulltext.tei.xml.
// A single bad PDF does not abort the run.
func Sync(ctx context.Context, store SyncStore, extractor Extractor, prefix string, log *slog.Logger) error {
	if store == nil {
		return fmt.Errorf("sync pdf xml: object store is nil")
	}
	if extractor == nil {
		return fmt.Errorf("sync pdf xml: extractor is nil")
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	log.Info("pdf-xml-sync starting", slog.String("prefix", prefix))
	start := time.Now()

	var (
		processed int
		skipped   int
		errs      int
		lastXML   string
	)

	walkErr := store.Walk(ctx, prefix, func(key string) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		paperDir, name, _ := strings.Cut(strings.TrimPrefix(key, prefix), "/")
		if paperDir == "" {
			return nil
		}
		if name == fulltextXMLName {
			lastXML = key
			return nil
		}
		if name != uploadPDFName {
			return nil
		}

		// In the sorted listing, fulltext.tei.xml comes before upload.pdf.
		xmlKey := strings.TrimSuffix(key, uploadPDFName) + fulltextXMLName
		if lastXML == xmlKey {
			skipped++
			log.Debug("skipping pdf with existing xml",
				slog.String("pdf", key),
				slog.String("xml", xmlKey),
			)
			return nil
		}

		if err := extractAndStoreXML(ctx, store, extractor, key, xmlKey); err != nil {
			errs++
			log.Warn("failed to extract pdf",
				slog.String("pdf", key),
				slog.String("error", err.Error()),
			)
			return ctx.Err()
		}

		processed++
		log.Info("extracted xml",
			slog.String("pdf", key),
			slog.String("xml", xmlKey),
		)
		return nil
	})
	if walkErr != nil {
		return walkErr
	}

	log.Info("pdf-xml-sync finished",
		slog.Int("processed", processed),
		slog.Int("skipped", skipped),
		slog.Int("errors", errs),
		slog.Duration("elapsed", time.Since(start)),
	)

	return nil
}

func extractAndStoreXML(ctx context.Context, store SyncStore, extractor Extractor, pdfKey, xmlKey string) error {
	obj, err := store.Get(ctx, pdfKey)
	if err != nil {
		return fmt.Errorf("open PDF for XML extraction: %w", err)
	}
	defer obj.Body.Close()

	xmlData, err := extractor.ExtractFulltext(ctx, obj.Body)
	if err != nil {
		return fmt.Errorf("extract XML from PDF: %w", err)
	}

	_, err = store.Put(ctx, objectstorage.PutObjectInput{
		Key:         xmlKey,
		Body:        bytes.NewReader(xmlData),
		Size:        int64(len(xmlData)),
		ContentType: xmlContentType,
	})
	if err != nil {
		return fmt.Errorf("store extracted XML: %w", err)
	}

	return nil
}
