// Package fileStorage is the S3-compatible object store (Garage, MinIO or
// Tigris). One Repository is built at startup and owns the bucket.
package fileStorage

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"net/url"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"refratia/backend/src/shared/profiling"
)

// API is the S3 surface the backend calls. *s3.Client implements it; the
// profiler wraps it and tests replace it.
type API interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	DeleteObject(context.Context, *s3.DeleteObjectInput, ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	CopyObject(context.Context, *s3.CopyObjectInput, ...func(*s3.Options)) (*s3.CopyObjectOutput, error)
	HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	ListObjectsV2(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
}

type Config struct {
	Bucket   string
	Endpoint string
	// PublicEndpoint signs the URLs the browser opens.
	PublicEndpoint string
}

// ConfigFromEnv reads the storage variables: any S3-compatible endpoint
// (Garage, MinIO, Tigris), first set name wins.
func ConfigFromEnv() (Config, error) {
	bucket := os.Getenv("BUCKET_NAME")
	if bucket == "" {
		return Config{}, errors.New("BUCKET_NAME não configurado")
	}
	internal := []string{"FILE_STORAGE_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "GARAGE_S3_API_URL"}
	public := []string{"FILE_STORAGE_PUBLIC_ENDPOINT_URL", "AWS_PUBLIC_ENDPOINT_URL_S3", "GARAGE_S3_PUBLIC_API_URL"}
	return Config{Bucket: bucket, Endpoint: firstEnv(internal), PublicEndpoint: firstEnv(append(public, internal...))}, nil
}

func firstEnv(names []string) string {
	for _, name := range names {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}

type Repository struct {
	API
	Bucket string
	// Presign signs browser URLs against the public endpoint.
	Presign *s3.PresignClient
}

// New builds the clients once; credentials and region come from the AWS
// environment variables.
func New(ctx context.Context, config Config) (*Repository, error) {
	awsConfig, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	client := func(endpoint string) *s3.Client {
		return s3.NewFromConfig(awsConfig, func(options *s3.Options) {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
		})
	}
	var api API = client(config.Endpoint)
	if profiling.Enabled() {
		api = profiledAPI{api}
	}
	return &Repository{API: api, Bucket: config.Bucket, Presign: s3.NewPresignClient(client(config.PublicEndpoint))}, nil
}

var (
	// ErrInvalidJSON marks an object that was read but does not decode.
	ErrInvalidJSON = errors.New("objeto JSON inválido")
	// ErrTooLarge marks an object bigger than the limit it was read with.
	ErrTooLarge = errors.New("objeto excede o limite de leitura")
)

// IsCorrupt reports an object that exists but cannot be used: it does not
// decode or exceeds its read limit. Storage failures are not corrupt.
func IsCorrupt(err error) bool {
	return errors.Is(err, ErrInvalidJSON) || errors.Is(err, ErrTooLarge)
}

func (repository *Repository) Get(ctx context.Context, key string) (*s3.GetObjectOutput, error) {
	return repository.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(repository.Bucket), Key: aws.String(key)})
}

// ReadBytes reads the object at key; one longer than limit bytes is
// ErrTooLarge. Storage errors come back as they are.
func (repository *Repository) ReadBytes(ctx context.Context, key string, limit int64) ([]byte, error) {
	object, err := repository.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer object.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(object.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s: %w", key, ErrTooLarge)
	}
	return raw, nil
}

// ReadJSON decodes the object at key into value (see ReadBytes); a body that
// does not decode wraps ErrInvalidJSON.
func (repository *Repository) ReadJSON(ctx context.Context, key string, limit int64, value any) error {
	raw, err := repository.ReadBytes(ctx, key, limit)
	if err != nil {
		return err
	}
	return DecodeJSON(raw, value)
}

// maxDecompressed caps the JSON a small gzip object may expand to; a longer
// one is cut there and fails to decode.
const maxDecompressed = 64 << 20

// DecodeJSON unmarshals raw into value, wrapping ErrInvalidJSON on failure.
// The 2026-12-09 storage migration left some objects gzipped without a
// Content-Encoding header, so gzip is recognized by its magic bytes (never
// valid JSON).
func DecodeJSON(raw []byte, value any) error {
	if bytes.HasPrefix(raw, []byte{0x1f, 0x8b}) {
		reader, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidJSON, err)
		}
		if raw, err = io.ReadAll(io.LimitReader(reader, maxDecompressed)); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidJSON, err)
		}
	}
	if err := json.Unmarshal(raw, value); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidJSON, err)
	}
	return nil
}

func (repository *Repository) Put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := repository.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(repository.Bucket), Key: aws.String(key),
		Body: bytes.NewReader(body), ContentType: aws.String(contentType),
	})
	return err
}

func (repository *Repository) Head(ctx context.Context, key string) (*s3.HeadObjectOutput, error) {
	return repository.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(repository.Bucket), Key: aws.String(key)})
}

func (repository *Repository) Delete(ctx context.Context, key string) error {
	_, err := repository.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(repository.Bucket), Key: aws.String(key)})
	return err
}

func (repository *Repository) Copy(ctx context.Context, from, to, contentType string) error {
	_, err := repository.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:            aws.String(repository.Bucket),
		Key:               aws.String(to),
		CopySource:        aws.String(url.PathEscape(repository.Bucket + "/" + from)),
		ContentType:       aws.String(contentType),
		MetadataDirective: types.MetadataDirectiveReplace,
	})
	return err
}

// Cleanup deletes keys best-effort. Leftovers are garbage that cmd/reconcile
// lists; keys carry patient names, so only counts are logged.
func (repository *Repository) Cleanup(ctx context.Context, keys []string) {
	var firstError error
	failed := 0
	for _, key := range keys {
		if err := repository.Delete(ctx, key); err != nil {
			failed++
			if firstError == nil {
				firstError = err
			}
		}
	}
	if failed > 0 {
		log.Printf("cleanup: %d/%d objects not deleted: %v", failed, len(keys), firstError)
	}
}

// ListAll yields every object under prefix.
func (repository *Repository) ListAll(ctx context.Context, prefix string) iter.Seq2[types.Object, error] {
	return func(yield func(types.Object, error) bool) {
		for page, err := range repository.pages(ctx, prefix, "") {
			if err != nil {
				yield(types.Object{}, err)
				return
			}
			for _, object := range page.Contents {
				if !yield(object, nil) {
					return
				}
			}
		}
	}
}

// ListFolders yields the sub-prefixes ("folders") directly under prefix.
func (repository *Repository) ListFolders(ctx context.Context, prefix string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		for page, err := range repository.pages(ctx, prefix, "/") {
			if err != nil {
				yield("", err)
				return
			}
			for _, folder := range page.CommonPrefixes {
				if !yield(aws.ToString(folder.Prefix), nil) {
					return
				}
			}
		}
	}
}

func (repository *Repository) pages(ctx context.Context, prefix, delimiter string) iter.Seq2[*s3.ListObjectsV2Output, error] {
	return func(yield func(*s3.ListObjectsV2Output, error) bool) {
		input := &s3.ListObjectsV2Input{Bucket: aws.String(repository.Bucket), Prefix: aws.String(prefix)}
		if delimiter != "" {
			input.Delimiter = aws.String(delimiter)
		}
		for {
			page, err := repository.ListObjectsV2(ctx, input)
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(page, nil) || !aws.ToBool(page.IsTruncated) || page.NextContinuationToken == nil {
				return
			}
			input.ContinuationToken = page.NextContinuationToken
		}
	}
}

func (repository *Repository) PresignGet(ctx context.Context, key string) (string, error) {
	signed, err := repository.Presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(repository.Bucket), Key: aws.String(key)})
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

func (repository *Repository) PresignPut(ctx context.Context, key, contentType string) (string, error) {
	signed, err := repository.Presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(repository.Bucket), Key: aws.String(key), ContentType: aws.String(contentType),
	})
	if err != nil {
		return "", err
	}
	return signed.URL, nil
}

// SignFiles sets "signed_url" on each object of files (a decoded JSON array)
// whose keyField names a key that allow accepts (nil accepts all). A file
// whose link cannot be signed is left without one.
func (repository *Repository) SignFiles(ctx context.Context, files any, keyField string, allow func(key string) bool) {
	// ponytail: files stays any: both callers hold decoded JSON ([]any of maps).
	items, _ := files.([]any)
	failed := 0
	var lastErr error
	for _, item := range items {
		file, _ := item.(map[string]any)
		key, _ := file[keyField].(string)
		if key == "" || allow != nil && !allow(key) {
			continue
		}
		signedURL, err := repository.PresignGet(ctx, key)
		if err != nil {
			failed, lastErr = failed+1, err
			continue
		}
		file["signed_url"] = signedURL
	}
	if failed > 0 {
		// Counts only: keys name patients.
		log.Printf("fileStorage: %d of %d signed URLs failed (last error type %T)", failed, len(items), lastErr)
	}
}

func IsNotFound(err error) bool {
	var apiError smithy.APIError
	return errors.As(err, &apiError) && (apiError.ErrorCode() == "NoSuchKey" || apiError.ErrorCode() == "NotFound")
}
