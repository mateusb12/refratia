package fileStorage

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// fakeAPI serves ListObjectsV2 from pages (by continuation token) and
// GetObject from body.
type fakeAPI struct {
	API
	pages map[string]*s3.ListObjectsV2Output
	calls int
	body  []byte
}

func (api *fakeAPI) ListObjectsV2(_ context.Context, input *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	api.calls++
	page, ok := api.pages[aws.ToString(input.ContinuationToken)]
	if !ok {
		return nil, errors.New("unexpected continuation token")
	}
	return page, nil
}

func (api *fakeAPI) GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(api.body))}, nil
}

func page(truncated bool, next *string, keys ...string) *s3.ListObjectsV2Output {
	output := &s3.ListObjectsV2Output{IsTruncated: aws.Bool(truncated), NextContinuationToken: next}
	for _, key := range keys {
		output.Contents = append(output.Contents, types.Object{Key: aws.String(key)})
	}
	return output
}

func TestListAllFollowsContinuationTokens(t *testing.T) {
	for _, test := range []struct {
		name      string
		pages     map[string]*s3.ListObjectsV2Output
		wantKeys  []string
		wantCalls int
	}{
		{"one page", map[string]*s3.ListObjectsV2Output{"": page(false, nil, "a", "b")}, []string{"a", "b"}, 1},
		{"two pages", map[string]*s3.ListObjectsV2Output{
			"":   page(true, aws.String("t1"), "a"),
			"t1": page(false, nil, "b"),
		}, []string{"a", "b"}, 2},
		// A truncated page without a token must end the listing, not loop
		// forever on the first page.
		{"truncated page without token", map[string]*s3.ListObjectsV2Output{"": page(true, nil, "a")}, []string{"a"}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &fakeAPI{pages: test.pages}
			repository := &Repository{API: api, Bucket: "b"}
			var keys []string
			for object, err := range repository.ListAll(context.Background(), "p/") {
				if err != nil {
					t.Fatal(err)
				}
				keys = append(keys, aws.ToString(object.Key))
			}
			if !slices.Equal(keys, test.wantKeys) || api.calls != test.wantCalls {
				t.Fatalf("keys %v in %d calls, want %v in %d", keys, api.calls, test.wantKeys, test.wantCalls)
			}
		})
	}
}

func TestReadJSONSeparatesTooLargeFromInvalid(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want error
	}{
		{"fits", `{"a":1}`, nil},
		{"exactly the limit", `{"ab":1}`, nil},
		{"over the limit", `{"abc":1}`, ErrTooLarge},
		{"invalid", `{nope}`, ErrInvalidJSON},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &Repository{API: &fakeAPI{body: []byte(test.body)}, Bucket: "b"}
			var value map[string]any
			err := repository.ReadJSON(context.Background(), "k", 8, &value)
			if test.want == nil && err != nil || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("err %v, want %v", err, test.want)
			}
			if test.want != nil && !IsCorrupt(err) {
				t.Fatalf("%v must be corrupt", err)
			}
		})
	}
}

func TestDecodeJSONReadsGzip(t *testing.T) {
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	writer.Write([]byte(`{"a":1}`))
	writer.Close()

	var value map[string]int
	if err := DecodeJSON(packed.Bytes(), &value); err != nil || value["a"] != 1 {
		t.Fatalf("value = %v, err = %v", value, err)
	}
	if err := DecodeJSON(packed.Bytes()[:packed.Len()/2], &value); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("truncated gzip: err = %v, want ErrInvalidJSON", err)
	}
}
