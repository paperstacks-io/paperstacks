package objectstorage

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func TestS3GetMissingObject(t *testing.T) {
	for _, tc := range []struct {
		code        string
		status      int
		wantMissing bool
	}{
		{code: "NoSuchKey", status: http.StatusNotFound, wantMissing: true},
		{code: "NoSuchBucket", status: http.StatusNotFound},
		{code: "AccessDenied", status: http.StatusForbidden},
	} {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, "<Error><Code>%s</Code><Message>test error</Message></Error>", tc.code)
			}))
			defer server.Close()
			store, err := NewS3Store(Config{Endpoint: server.URL, Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: "test", Bucket: "test-bucket"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			_, err = store.Get(t.Context(), "missing.xml")
			if err == nil || errors.Is(err, ErrObjectNotFound) != tc.wantMissing {
				t.Fatalf("Get error = %v, want missing = %v", err, tc.wantMissing)
			}
			if tc.wantMissing {
				var missing *types.NoSuchKey
				if !errors.As(err, &missing) {
					t.Fatalf("original S3 error lost: %v", err)
				}
			}
		})
	}
}
