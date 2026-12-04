package fileStorage

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"refratia/backend/src/shared/profiling"
)

// profiledAPI times every Garage call as a garage.<op> span. Only installed
// when profiling is on. GetObject is timed to the response headers; reading
// the body happens in the caller.
type profiledAPI struct{ API }

func (repository profiledAPI) PutObject(ctx context.Context, input *s3.PutObjectInput, options ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	span := profiling.Start(ctx, "garage.put")
	if input.ContentLength != nil {
		span.Set("bytes", *input.ContentLength)
	}
	output, err := repository.API.PutObject(ctx, input, options...)
	span.End(err)
	return output, err
}

func (repository profiledAPI) GetObject(ctx context.Context, input *s3.GetObjectInput, options ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	span := profiling.Start(ctx, "garage.get")
	output, err := repository.API.GetObject(ctx, input, options...)
	if err == nil && output.ContentLength != nil {
		span.Set("bytes", *output.ContentLength)
	}
	span.Set("not_found", err != nil && IsNotFound(err)).End(err)
	return output, err
}

func (repository profiledAPI) DeleteObject(ctx context.Context, input *s3.DeleteObjectInput, options ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	span := profiling.Start(ctx, "garage.delete")
	output, err := repository.API.DeleteObject(ctx, input, options...)
	span.End(err)
	return output, err
}

func (repository profiledAPI) CopyObject(ctx context.Context, input *s3.CopyObjectInput, options ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	span := profiling.Start(ctx, "garage.copy")
	output, err := repository.API.CopyObject(ctx, input, options...)
	span.End(err)
	return output, err
}

func (repository profiledAPI) HeadObject(ctx context.Context, input *s3.HeadObjectInput, options ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	span := profiling.Start(ctx, "garage.head")
	output, err := repository.API.HeadObject(ctx, input, options...)
	span.Set("not_found", err != nil && IsNotFound(err)).End(err)
	return output, err
}

func (repository profiledAPI) ListObjectsV2(ctx context.Context, input *s3.ListObjectsV2Input, options ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	span := profiling.Start(ctx, "garage.list")
	output, err := repository.API.ListObjectsV2(ctx, input, options...)
	if err == nil {
		span.Set("keys", len(output.Contents)+len(output.CommonPrefixes))
	}
	span.End(err)
	return output, err
}
