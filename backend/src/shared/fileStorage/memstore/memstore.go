// Package memstore is an in-memory fileStorage.API for tests, with a hook to
// make chosen calls fail.
package memstore

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"refratia/backend/src/shared/fileStorage"
)

type Store struct {
	mutex   sync.Mutex
	objects map[string][]byte
	// Fail, when set, may fail an operation ("put", "get", "head",
	// "delete", "copy", "list") on key (the prefix for "list").
	Fail func(operation, key string) error
}

// New returns a repository over an empty store.
func New() (*fileStorage.Repository, *Store) {
	store := &Store{objects: map[string][]byte{}}
	signer := s3.New(s3.Options{Region: "test", BaseEndpoint: aws.String("http://memstore"), UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		})})
	return &fileStorage.Repository{API: store, Bucket: "test", Presign: s3.NewPresignClient(signer)}, store
}

func (store *Store) Set(key string, data []byte) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.objects[key] = data
}

func (store *Store) Object(key string) ([]byte, bool) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	data, ok := store.objects[key]
	return data, ok
}

func (store *Store) fail(operation, key string) error {
	if store.Fail == nil {
		return nil
	}
	return store.Fail(operation, key)
}

var notFound = &smithy.GenericAPIError{Code: "NoSuchKey"}

func (store *Store) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	key := aws.ToString(input.Key)
	if err := store.fail("put", key); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(input.Body)
	if err != nil {
		return nil, err
	}
	store.Set(key, data)
	return &s3.PutObjectOutput{}, nil
}

func (store *Store) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	key := aws.ToString(input.Key)
	if err := store.fail("get", key); err != nil {
		return nil, err
	}
	data, ok := store.Object(key)
	if !ok {
		return nil, notFound
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data)), ContentLength: aws.Int64(int64(len(data)))}, nil
}

func (store *Store) HeadObject(_ context.Context, input *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	key := aws.ToString(input.Key)
	if err := store.fail("head", key); err != nil {
		return nil, err
	}
	data, ok := store.Object(key)
	if !ok {
		return nil, &smithy.GenericAPIError{Code: "NotFound"}
	}
	return &s3.HeadObjectOutput{ContentLength: aws.Int64(int64(len(data)))}, nil
}

func (store *Store) DeleteObject(_ context.Context, input *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	key := aws.ToString(input.Key)
	if err := store.fail("delete", key); err != nil {
		return nil, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	delete(store.objects, key)
	return &s3.DeleteObjectOutput{}, nil
}

func (store *Store) CopyObject(_ context.Context, input *s3.CopyObjectInput, _ ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	key := aws.ToString(input.Key)
	if err := store.fail("copy", key); err != nil {
		return nil, err
	}
	source, _ := url.PathUnescape(aws.ToString(input.CopySource))
	_, from, _ := strings.Cut(source, "/") // "<bucket>/<key>"
	data, ok := store.Object(from)
	if !ok {
		return nil, notFound
	}
	store.Set(key, data)
	return &s3.CopyObjectOutput{}, nil
}

// ListObjectsV2 answers in one page.
func (store *Store) ListObjectsV2(_ context.Context, input *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	prefix, delimiter := aws.ToString(input.Prefix), aws.ToString(input.Delimiter)
	if err := store.fail("list", prefix); err != nil {
		return nil, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	output := &s3.ListObjectsV2Output{IsTruncated: aws.Bool(false)}
	folders := map[string]bool{}
	keys := make([]string, 0, len(store.objects))
	for key := range store.objects {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		if delimiter != "" {
			if folder, _, nested := strings.Cut(rest, delimiter); nested {
				if !folders[folder] {
					folders[folder] = true
					output.CommonPrefixes = append(output.CommonPrefixes, types.CommonPrefix{Prefix: aws.String(prefix + folder + delimiter)})
				}
				continue
			}
		}
		output.Contents = append(output.Contents, types.Object{Key: aws.String(key), Size: aws.Int64(int64(len(store.objects[key])))})
	}
	return output, nil
}
