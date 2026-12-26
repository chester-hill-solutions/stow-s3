package bloodapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func TestBloodMigrationCommand(t *testing.T) {
	binary := migrationCandidate(t)
	source, _ := migrationSeed(t)
	parent := filepath.Dir(source)
	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"migrate"}, args...)...)
		cmd.Dir = parent
		cmd.Env = envWithout("STOW_")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	before := migrationSnapshot(t, parent)
	for _, flag := range []string{"--help", "-h"} {
		out, err := run(flag)
		bloodCheck(t, err == nil && strings.Contains(out, "--from COPY --to NEW"), "%s: %v %s", flag, err, out)
	}
	for _, args := range [][]string{
		{}, {"--from", "source"}, {"--to", "new"}, {"--from", "source", "--to", ""},
		{"--from", "source", "--to", "new", "--to", "again"},
		{"--from", "--to", "--to", "new"}, {"--from=source", "--to=new", "--force"},
		{"--from=source", "--to=new", "extra"},
	} {
		out, err := run(args...)
		var exit *exec.ExitError
		bloodCheck(t, errors.As(err, &exit) && exit.ExitCode() == 2 && strings.Contains(out, "usage:"), "bad usage %v: %v %s", args, err, out)
	}
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, parent)), "bad arguments changed the store")
	out, err := run("--to=new", "--from", "source")
	bloodCheck(t, err == nil && strings.Contains(out, "Migrated 1 bucket, 1 object and 1 open upload"), "relative paths: %v %s", err, out)
	info, err := os.Stat(filepath.Join(parent, "new"))
	bloodMust(t, err, "published store")
	bloodCheck(t, info.IsDir() && info.Mode().Perm() == 0o700, "unexpected destination mode %v", info.Mode())
}

func TestBloodMigrationRefusesInvalidFilenames(t *testing.T) {
	binary := migrationCandidate(t)
	source, _ := migrationSeed(t)
	objects := filepath.Join(source, "buckets", "bucket", "objects")
	invalid := filepath.Join(objects, "bad\xff")
	if err := os.WriteFile(invalid, []byte("unknown"), 0o600); err != nil {
		if errors.Is(err, syscall.EILSEQ) || errors.Is(err, syscall.EINVAL) {
			t.Skip("filesystem rejects non-UTF-8 names")
		}
		t.Fatal(err)
	}
	migrateStore(t, binary, source, filepath.Join(filepath.Dir(source), "new"), "filenames")
	data, err := os.ReadFile(invalid)
	bloodCheck(t, err == nil && string(data) == "unknown", "migration touched an unrepresentable file: %v", err)
}

func TestBloodMigrationRefusesDuplicateObjectKeys(t *testing.T) {
	binary := migrationCandidate(t)
	source, _ := migrationSeed(t)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("key")))
	shard := filepath.Join(source, "buckets/bucket/objects/_long", digest[:2])
	bloodMust(t, os.MkdirAll(shard, 0o700), "create alternate key layout")
	record := `{"version":1,"key":"key","data":"YQ==","etag":"\"0cc175b9c0f1b6a831c399e269772661\"","last_modified":"2025-01-02T00:00:00Z"}`
	bloodMust(t, os.WriteFile(filepath.Join(shard, digest), []byte(record), 0o600), "create conflicting digest record")
	checkMigrationRefusal(t, binary, source, "duplicate")
}

// The legacy writer discards the completed object's original part boundaries.
// Verify that the candidate retains the public validator, states this limit and
// checks the independently recorded checksum against the complete payload.
func TestBloodReleasedCompositeETag(t *testing.T) {
	b := releaseBinaries(t)
	parent := t.TempDir()
	original := filepath.Join(parent, "original")
	fields, cmd := migrationServer(t, b.previous, original)
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("composite"), ChecksumAlgorithm: types.ChecksumAlgorithmSha256}
	_, err := client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: input.Bucket})
	bloodMust(t, err, "create previous-release bucket")
	upload, err := client.CreateMultipartUpload(t.Context(), input)
	bloodMust(t, err, "create previous-release multipart")
	var completed []types.CompletedPart
	chunks := []string{strings.Repeat("abcde", 1<<20), "last"}
	for i, chunk := range chunks {
		part := &s3.UploadPartInput{Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId, PartNumber: aws.Int32(int32(i + 1)), Body: strings.NewReader(chunk)}
		result, err := client.UploadPart(t.Context(), part)
		bloodMust(t, err, "upload part")
		completed = append(completed, types.CompletedPart{ETag: result.ETag, PartNumber: part.PartNumber})
	}
	response, err := client.CompleteMultipartUpload(t.Context(), &s3.CompleteMultipartUploadInput{
		Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: completed},
	})
	bloodMust(t, err, "complete previous-release multipart")
	tag := aws.ToString(response.ETag)
	bloodCheck(t, strings.HasSuffix(tag, `-2"`), "unexpected composite ETag %s", tag)
	body := strings.Join(chunks, "")
	sum := sha256.Sum256([]byte(body))
	checksum := base64.StdEncoding.EncodeToString(sum[:])
	check := func(fields map[string]string, etag string) {
		t.Helper()
		r, data := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/composite", headers: map[string]string{"If-Match": etag, "X-Amz-Checksum-Mode": "ENABLED"}}, 200)
		bloodCheck(t, r.Header.Get("ETag") == etag && r.Header.Get("X-Amz-Checksum-Sha256") == checksum && data == body, "completed multipart changed: ETag=%s checksum=%s bytes=%d", r.Header.Get("ETag"), r.Header.Get("X-Amz-Checksum-Sha256"), len(data))
	}
	check(fields, tag)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	originalState := migrationSnapshot(t, original)
	for _, tc := range []struct{ name, tag string }{{"original-tag", tag}, {"unverifiable", `"00000000000000000000000000000000-2"`}} {
		t.Run(tc.name, func(t *testing.T) {
			source := migrationCopy(t, original, tc.name)
			path := filepath.Join(source, "buckets/bucket/objects", hex.EncodeToString([]byte(*input.Key)))
			if tc.tag != tag {
				editMigrationFile(t, path, func(raw []byte) []byte { return bytes.Replace(raw, []byte(tag), []byte(tc.tag), 1) })
			}
			target := source + "-new"
			output := migrateStore(t, b.candidate, source, target, "")
			bloodCheck(t, strings.Contains(output, "Preserved 1 composite ETag") && strings.Contains(output, "verify these objects"), "missing composite ETag notice: %s", output)
			got, server := migrationServer(t, b.candidate, target)
			check(got, tc.tag)
			bloodSignalShutdown(t, server, syscall.SIGTERM)
			editMigrationFile(t, path, func(raw []byte) []byte { raw[len(raw)-1] ^= 1; return raw })
			migrateStore(t, b.candidate, source, target+"-corrupt", "checksum")
		})
	}
	bloodCheck(t, maps.Equal(originalState, migrationSnapshot(t, original)), "original changed during composite migration")
}

func TestBloodMigrationPartTimestampAndChecksum(t *testing.T) {
	binary := migrationCandidate(t)
	source, upload := migrationSeed(t)
	stamp := time.Date(2024, 1, 9, 12, 34, 56, 0, time.UTC)
	bloodMust(t, os.Chtimes(filepath.Join(source, upload, "part-00003"), stamp, stamp), "stamp legacy part")
	target := source + "-new"
	migrateStore(t, binary, source, target, "")
	fields, cmd := migrationServer(t, binary, target)
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	p := &s3.ListPartsInput{Bucket: aws.String("bucket"), Key: aws.String("pending"), UploadId: aws.String(filepath.Base(upload))}
	list, err := client.ListParts(t.Context(), p)
	bloodMust(t, err, "list imported part")
	bloodCheck(t, len(list.Parts) == 1 && aws.ToInt32(list.Parts[0].PartNumber) == 3 && stamp.Equal(aws.ToTime(list.Parts[0].LastModified)), "wrong part identity or time: %v", list.Parts)
	_, err = client.CompleteMultipartUpload(t.Context(), &s3.CompleteMultipartUploadInput{
		Bucket: p.Bucket, Key: p.Key, UploadId: p.UploadId, MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{ETag: list.Parts[0].ETag, PartNumber: list.Parts[0].PartNumber}}},
	})
	bloodMust(t, err, "complete old part")
	r, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/pending", headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}}, 200)
	sum := sha256.Sum256([]byte("part"))
	bloodCheck(t, body == "part" && r.Header.Get("X-Amz-Checksum-Sha256") == base64.StdEncoding.EncodeToString(sum[:]), "upload checksum policy was lost: %v", r.Header)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
}
