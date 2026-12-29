package bloodapp

import (
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Exercise the real Blood CLI as a signed S3 gateway against only a synthetic,
// loopback S3 provider. Provider reads and Blood's local S3 semantics are
// checked separately: this profile intentionally does not authorize live writes.
func TestBloodProviderLoopbackSignedS3(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	upstream := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, upstream, "bucket")

	dataDir, cacheDir := t.TempDir(), t.TempDir()
	fields, _ := startTestBlood(t, bloodRunThroughEnv(endpoint), "serve", "--port=0", "--mode=run-through",
		"--data-dir", dataDir, "--cache-dir", cacheDir)
	gateway := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, gateway, "bucket")

	t.Run("paged list continuation", func(t *testing.T) {
		for _, key := range []string{"page/a", "page/b", "page/c"} {
			bloodClientPut(t, ctx, upstream, key, "upstream:"+key)
		}
		first, err := gateway.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String("page/"), MaxKeys: aws.Int32(2)})
		bloodMust(t, err, "first provider-backed list page")
		bloodCheck(t, aws.ToBool(first.IsTruncated) && first.NextContinuationToken != nil && len(first.Contents) == 2,
			"first page truncated=%t token=%q contents=%v", aws.ToBool(first.IsTruncated), aws.ToString(first.NextContinuationToken), first.Contents)
		second, err := gateway.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String("page/"), MaxKeys: aws.Int32(2), ContinuationToken: first.NextContinuationToken})
		bloodMust(t, err, "continued provider-backed list")
		got := make([]string, 0, len(first.Contents)+len(second.Contents))
		for _, obj := range append(first.Contents, second.Contents...) {
			got = append(got, aws.ToString(obj.Key))
		}
		bloodCheck(t, !aws.ToBool(second.IsTruncated) && len(second.Contents) == 1 && strings.Join(got, ",") == "page/a,page/b,page/c",
			"paged results contain gaps or duplicates: %v, second truncated=%t", got, aws.ToBool(second.IsTruncated))
	})

	t.Run("signed get and head metadata", func(t *testing.T) {
		_, err := upstream.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("metadata/item"),
			Body: strings.NewReader("loopback payload"), ContentType: aws.String("text/plain"), Metadata: map[string]string{"origin": "synthetic"}})
		bloodMust(t, err, "seed loopback metadata object")
		got, err := gateway.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("metadata/item")})
		bloodMust(t, err, "signed provider-backed GET")
		body, err := io.ReadAll(got.Body)
		_ = got.Body.Close()
		bloodMust(t, err, "read signed GET")
		bloodCheck(t, string(body) == "loopback payload" && aws.ToString(got.ContentType) == "text/plain" && got.Metadata["origin"] == "synthetic" && aws.ToString(got.ETag) != "",
			"GET bytes or metadata differ: bytes=%q type=%q metadata=%v etag=%q", body, aws.ToString(got.ContentType), got.Metadata, aws.ToString(got.ETag))
		head, err := gateway.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String("metadata/item")})
		bloodMust(t, err, "signed provider-backed HEAD")
		bloodCheck(t, aws.ToString(head.ContentType) == "text/plain" && head.Metadata["origin"] == "synthetic" && aws.ToString(head.ETag) == aws.ToString(got.ETag),
			"HEAD metadata differs from GET: type=%q metadata=%v etag=%q", aws.ToString(head.ContentType), head.Metadata, aws.ToString(head.ETag))
	})

	t.Run("multipart checksum complete and abort", func(t *testing.T) {
		key := "multipart/completed"
		created, err := gateway.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String(key), ChecksumAlgorithm: types.ChecksumAlgorithmCrc32})
		bloodMust(t, err, "create multipart upload")
		part, err := gateway.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String("bucket"), Key: aws.String(key), UploadId: created.UploadId,
			PartNumber: aws.Int32(1), Body: strings.NewReader("checked part"), ChecksumAlgorithm: types.ChecksumAlgorithmCrc32})
		bloodMust(t, err, "upload checksummed part")
		bloodCheck(t, aws.ToString(part.ChecksumCRC32) == "8s5vgg==" && aws.ToString(part.ETag) != "", "part omitted checksum or ETag: %+v", part)
		_, err = gateway.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String(key), UploadId: created.UploadId,
			MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: aws.Int32(1), ETag: part.ETag, ChecksumCRC32: part.ChecksumCRC32}}}})
		bloodMust(t, err, "complete checksummed multipart upload")
		bloodCheck(t, bloodClientBody(t, ctx, gateway, "bucket", key) == "checked part", "completed multipart bytes differ")

		aborted, err := gateway.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("multipart/aborted")})
		bloodMust(t, err, "create upload to abort")
		_, err = gateway.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String("bucket"), Key: aws.String("multipart/aborted"), UploadId: aborted.UploadId,
			PartNumber: aws.Int32(1), Body: strings.NewReader("discard me")})
		bloodMust(t, err, "upload abort verification part")
		_, err = gateway.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("multipart/aborted"), UploadId: aborted.UploadId})
		bloodMust(t, err, "abort multipart upload")
		_, err = gateway.ListParts(ctx, &s3.ListPartsInput{Bucket: aws.String("bucket"), Key: aws.String("multipart/aborted"), UploadId: aborted.UploadId})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "NoSuchUpload", "aborted upload remained addressable: %v", err)
		_, err = gateway.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String("multipart/aborted")})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "NotFound", "abort published an object: %v", err)
	})

	t.Run("local conditional write success and conflicts", func(t *testing.T) {
		key := "conditional/local"
		first, err := gateway.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("first"), IfNoneMatch: aws.String("*")})
		bloodMust(t, err, "conditional create")
		_, err = gateway.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("must not replace"), IfNoneMatch: aws.String("*")})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "PreconditionFailed", "If-None-Match conflict was not reported: %v", err)
		updated, err := gateway.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("updated"), IfMatch: first.ETag})
		bloodMust(t, err, "conditional replace")
		_, err = gateway.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("stale write"), IfMatch: first.ETag})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "PreconditionFailed", "stale If-Match conflict was not reported: %v", err)
		bloodCheck(t, aws.ToString(updated.ETag) != aws.ToString(first.ETag) && bloodClientBody(t, ctx, gateway, "bucket", key) == "updated",
			"conditional writes did not preserve the winning bytes")
		// Gateway-local writes must not be confused with provider write semantics.
		_, err = upstream.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key)})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "NotFound", "gateway-local conditional write reached the synthetic provider: %v", err)
	})
}
