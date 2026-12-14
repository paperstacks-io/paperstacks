package objectstorage

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestDeletePrefixRejectsUnsafePrefixes(t *testing.T) {
	for _, prefix := range []string{"", "/", "papers/", "papers/abc", "papers//", "papers/../", "papers/ /"} {
		if err := new(S3Store).DeletePrefix(t.Context(), prefix); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("DeletePrefix(%q) = %v", prefix, err)
		}
	}
}

func TestDeletePrefix(t *testing.T) {
	const prefix = "papers/abc/"
	for _, scenario := range []string{"empty", "paginated", "partial failure", "outside prefix"} {
		t.Run(scenario, func(t *testing.T) {
			deleted := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				q := r.URL.Query()
				switch {
				case r.Method == "GET" && q.Get("prefix") == prefix:
					fmt.Fprint(w, "<ListBucketResult>")
					switch {
					case scenario == "empty":
					case scenario == "outside prefix":
						fmt.Fprint(w, "<Contents><Key>papers/abcdef/file</Key></Contents>")
					case q.Get("continuation-token") == "next":
						fmt.Fprint(w, "<Contents><Key>papers/abc/1000</Key></Contents>")
					default:
						for i := range 1000 {
							fmt.Fprintf(w, "<Contents><Key>papers/abc/%d</Key></Contents>", i)
						}
						fmt.Fprint(w, "<IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken>")
					}
					fmt.Fprint(w, "</ListBucketResult>")
				case r.Method == "POST" && q.Has("delete"):
					var batch struct {
						Keys []string `xml:"Object>Key"`
					}
					if err := xml.NewDecoder(r.Body).Decode(&batch); err != nil {
						t.Error(err)
					}
					if len(batch.Keys) != min(1000, 1001-deleted) {
						t.Errorf("unexpected batch size %d", len(batch.Keys))
					}
					for _, key := range batch.Keys {
						if key != fmt.Sprintf("%s%d", prefix, deleted) {
							t.Errorf("unexpected key %q", key)
						}
						deleted++
					}
					if scenario == "partial failure" {
						fmt.Fprint(w, "<DeleteResult><Error><Key>papers/abc/1</Key><Code>AccessDenied</Code></Error></DeleteResult>")
						return
					}
					fmt.Fprint(w, "<DeleteResult/>")
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			store, err := NewS3Store(Config{Endpoint: server.URL, Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: "test", Bucket: "test-bucket"}, slog.Default())
			if err != nil {
				t.Fatal(err)
			}
			err = store.DeletePrefix(t.Context(), prefix)
			server.Close()
			switch scenario {
			case "partial failure":
				if err == nil || !strings.Contains(err.Error(), "AccessDenied") || deleted != 1000 {
					t.Fatalf("attempted %d deletes, error = %v", deleted, err)
				}
			case "outside prefix":
				if err == nil || deleted != 0 {
					t.Fatalf("attempted %d deletes, error = %v", deleted, err)
				}
			default:
				if err != nil || (scenario == "paginated" && deleted != 1001) || (scenario == "empty" && deleted != 0) {
					t.Fatalf("attempted %d deletes, error = %v", deleted, err)
				}
			}
		})
	}
}
