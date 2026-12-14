package objectstorage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go/middleware"
)

type S3Store struct {
	client *s3.Client
	bucket string
	logger *slog.Logger
}

func NewS3Store(cfg Config, logger *slog.Logger) (*S3Store, error) {
	if ok, err := cfg.Validate(); !ok {
		return nil, err
	}

	client := s3.NewFromConfig(aws.Config{
		Region:      cfg.Region,
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, "")),
	}, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = true
		o.APIOptions = append(o.APIOptions, func(stack *middleware.Stack) error {
			// Google Cloud changes Accept-Encoding, invalidating signatures that include it.
			_, err := stack.Finalize.Remove("DisableAcceptEncodingGzip")
			return err
		})
	})

	return &S3Store{
		client: client,
		bucket: cfg.Bucket,
		logger: logger,
	}, nil
}

func (s *S3Store) Check(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)})
	if err != nil {
		return fmt.Errorf("check object storage bucket %q: %w", s.bucket, err)
	}

	return nil
}

func (s *S3Store) Put(ctx context.Context, input PutObjectInput) (ObjectInfo, error) {
	key := strings.TrimSpace(input.Key)
	if key == "" {
		return ObjectInfo{}, fmt.Errorf("%w: missing object key", ErrInvalidConfig)
	}

	out, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          input.Body,
		ContentLength: aws.Int64(input.Size),
		ContentType:   aws.String(input.ContentType),
		Metadata:      input.Metadata,
	})
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("put object %q: %w", key, err)
	}

	return ObjectInfo{
		Key:         key,
		ETag:        strings.Trim(aws.ToString(out.ETag), "\""),
		Size:        input.Size,
		ContentType: input.ContentType,
		Metadata:    input.Metadata,
	}, nil
}

func (s *S3Store) Get(ctx context.Context, key string) (*Object, error) {
	if key == "" {
		return nil, fmt.Errorf("%w: missing object key", ErrInvalidConfig)
	}

	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		var missingKey *types.NoSuchKey
		if errors.As(err, &missingKey) {
			return nil, fmt.Errorf("get object %q: %w: %w", key, ErrObjectNotFound, err)
		}
		return nil, fmt.Errorf("get object %q: %w", key, err)
	}

	return &Object{
		Body: out.Body,
		Info: ObjectInfo{
			Key:         key,
			ETag:        strings.Trim(aws.ToString(out.ETag), "\""),
			Size:        aws.ToInt64(out.ContentLength),
			ContentType: aws.ToString(out.ContentType),
			Metadata:    out.Metadata,
		},
	}, nil
}

func (s *S3Store) Delete(ctx context.Context, key string) error {
	if key == "" {
		return fmt.Errorf("%w: missing object key", ErrInvalidConfig)
	}

	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("delete object %q: %w", key, err)
	}

	return nil
}

func (s *S3Store) Exists(ctx context.Context, key string) (bool, error) {
	if key == "" {
		return false, fmt.Errorf("%w: missing object key", ErrInvalidConfig)
	}

	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return false, fmt.Errorf("check object %q: %w", key, err)
	}

	return true, nil
}

func (s *S3Store) Walk(ctx context.Context, prefix string, fn func(key string) error) error {
	paginator := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(prefix),
	})

	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("list objects with prefix %q: %w", prefix, err)
		}

		for _, obj := range page.Contents {
			key := aws.ToString(obj.Key)
			if key == "" {
				continue
			}
			if err := fn(key); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *S3Store) DeletePrefix(ctx context.Context, prefix string) error {
	dir, ok := strings.CutSuffix(prefix, "/")
	if !ok || !strings.Contains(dir, "/") {
		return fmt.Errorf("%w: expected a nested prefix ending in /", ErrInvalidConfig)
	}
	for part := range strings.SplitSeq(dir, "/") {
		if strings.TrimSpace(part) == "" || part == "." || part == ".." {
			return fmt.Errorf("%w: invalid prefix %q", ErrInvalidConfig, prefix)
		}
	}

	var batch []types.ObjectIdentifier
	err := s.Walk(ctx, prefix, func(key string) error {
		if !strings.HasPrefix(key, prefix) {
			return fmt.Errorf("unexpected object %q outside prefix %q", key, prefix)
		}
		batch = append(batch, types.ObjectIdentifier{Key: aws.String(key)})
		if len(batch) < 1000 {
			return nil
		}
		err := s.deleteBatch(ctx, batch)
		batch = batch[:0]
		return err
	})
	if err != nil || len(batch) == 0 {
		return err
	}
	return s.deleteBatch(ctx, batch)
}

func (s *S3Store) deleteBatch(ctx context.Context, batch []types.ObjectIdentifier) error {
	out, err := s.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(s.bucket),
		Delete: &types.Delete{Objects: batch, Quiet: aws.Bool(true)},
	})
	if err != nil {
		return fmt.Errorf("delete object batch: %w", err)
	}
	if len(out.Errors) > 0 {
		first := out.Errors[0]
		return fmt.Errorf("delete object %q: %s: %s", aws.ToString(first.Key), aws.ToString(first.Code), aws.ToString(first.Message))
	}
	return nil
}
