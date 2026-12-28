package bloodapp

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Verify the physical store as well as the view returned by the S3 API.
func bloodBodyFile(dir, key string) string {
	return filepath.Join(dir, "bodies", fmt.Sprintf("%x", sha256.Sum256([]byte("bucket|"+key))))
}

func openBloodBodies(t *testing.T, dir string) (*s3.Client, *exec.Cmd) {
	t.Helper()
	ready, cmd := startTestBlood(t, nil, "serve", "--data-dir", dir, "--port=0", "--max-bytes=8192")
	return s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"]), cmd
}

func deleteBloodBody(t *testing.T, client *s3.Client, key string) error {
	t.Helper()
	_, err := client.DeleteObject(t.Context(), &s3.DeleteObjectInput{
		Bucket: aws.String("bucket"), Key: aws.String(key),
	}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
	return err
}

func TestBloodReadsBindBodyAndValidators(t *testing.T) {
	binary := migrationCandidate(t)
	for _, kind := range []string{"native", "migrated", "copied"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if kind == "native" {
				client, cmd := openBloodBodies(t, dir)
				bloodClientCreateBucket(t, t.Context(), client, "bucket")
				bloodClientPut(t, t.Context(), client, "key", "data")
				bloodClientPut(t, t.Context(), client, "other", "next")
				bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			} else {
				source, _ := migrationSeed(t)
				dest := filepath.Join(filepath.Dir(source), "destination")
				migrateStore(t, binary, source, dest, "")
				if kind == "copied" {
					bloodMust(t, os.CopyFS(dir, os.DirFS(dest)), "copy published store")
				} else {
					dir = dest
				}
			}
			fields, cmd := migrationServer(t, binary, dir)
			req := bloodS3Request{method: "GET", path: "/bucket/key"}
			valid, body := migrationRequest(t, fields, req, 200)
			bloodCheck(t, body == "data", "failed to read published bytes")
			part := req
			part.headers = map[string]string{"Range": "bytes=1-2", "If-Match": valid.Header.Get("ETag")}
			_, body = migrationRequest(t, fields, part, 206)
			bloodCheck(t, body == "at", "failed to read published range")
			path := bloodBodyFile(dir, "key")
			bloodMust(t, os.Rename(path, path+".held"), "hold verified file")
			bloodMust(t, os.WriteFile(path, []byte("diff"), 0600), "substitute same-size body")
			for pass := range 2 {
				for _, read := range []bloodS3Request{req, part} {
					response, got := bloodSignedRequest(t, fields, read)
					if response.StatusCode != 500 || response.Header.Get("ETag") != "" {
						t.Errorf("open %d: served a different file for %v: %d %q %.64q", pass, read.headers, response.StatusCode, response.Header.Get("ETag"), got)
					}
				}
				bloodSignalShutdown(t, cmd, syscall.SIGTERM)
				if pass == 0 {
					fields, cmd = migrationServer(t, binary, dir)
				}
			}
			data, err := os.ReadFile(path)
			bloodMust(t, err, "inspect preserved file")
			bloodCheck(t, string(data) == "diff", "read recovery removed unverified bytes")
		})
	}
}

func TestBloodReclaimsRetiredBodies(t *testing.T) {
	dir := t.TempDir()
	client, cmd := openBloodBodies(t, dir)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodClientPut(t, ctx, client, "live", "held")
	unrelated := filepath.Join(dir, "bodies", strings.Repeat("f", 64))
	bloodMust(t, os.WriteFile(unrelated, []byte("unknown"), 0600), "seed unrelated file")
	for _, key := range []string{"single", "empty", "batch", "other", "again", "failed"} {
		bloodClientPut(t, ctx, client, key, "old")
	}
	// An unrelated publication must not drop proof of earlier ownership.
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	client, cmd = openBloodBodies(t, dir)
	restore := bloodBlockSnapshot(t, dir)
	err := deleteBloodBody(t, client, "failed")
	restore()
	bloodCheck(t, err != nil, "acknowledged delete without a durable snapshot")
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "failed") == "old", "failed delete changed the prior version")
	for _, key := range []string{"single", "single", "again"} {
		bloodMust(t, deleteBloodBody(t, client, key), "delete "+key)
	}
	bloodClientPut(t, ctx, client, "again", "new")
	bloodClientPut(t, ctx, client, "empty", "")
	batch := []types.ObjectIdentifier{{Key: aws.String("batch")}, {Key: aws.String("other")}, {Key: aws.String("batch")}}
	out, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String("bucket"), Delete: &types.Delete{Objects: batch}})
	bloodMust(t, err, "delete batch")
	bloodCheck(t, len(out.Errors) == 0, "batch failures: %v", out.Errors)
	for i := 0; i < 2; i++ {
		bloodSignalShutdown(t, cmd, syscall.SIGTERM)
		client, cmd = openBloodBodies(t, dir)
		for _, key := range []string{"single", "empty", "batch", "other"} {
			if _, err := os.Lstat(bloodBodyFile(dir, key)); !os.IsNotExist(err) {
				t.Errorf("reopen %d: retained retired %s payload: %v", i+1, key, err)
			}
		}
		for key, body := range map[string]string{"live": "held", "empty": "", "failed": "old", "again": "new"} {
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", key) == body, "wrong bytes for %s", key)
		}
		data, err := os.ReadFile(unrelated)
		bloodMust(t, err, "read unrelated file")
		bloodCheck(t, string(data) == "unknown", "unrelated file changed")
	}
}

func TestBloodRefusesUnownedBodies(t *testing.T) {
	for _, shape := range []string{"before-open", "after-open", "hardlink", "symlink", "directory", "copied-store", "untracked"} {
		t.Run(shape, func(t *testing.T) {
			dir := t.TempDir()
			client, cmd := openBloodBodies(t, dir)
			ctx := t.Context()
			bloodClientCreateBucket(t, ctx, client, "bucket")
			if shape != "untracked" {
				bloodClientPut(t, ctx, client, "key", "value")
			}
			bloodClientPut(t, ctx, client, "other", "untouched")
			bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			if shape == "copied-store" {
				copyDir := t.TempDir()
				bloodMust(t, os.CopyFS(copyDir, os.DirFS(dir)), "copy store")
				dir = copyDir
			}
			path := bloodBodyFile(dir, "key")
			fixture := func() {
				bloodMust(t, os.Rename(path, path+".original"), "set original aside")
				bloodMust(t, os.WriteFile(path, []byte("value"), 0600), "replace with identical bytes")
			}
			switch shape {
			case "before-open":
				fixture()
			case "untracked":
				bloodMust(t, os.WriteFile(path, []byte("stray"), 0600), "unknown canonical file")
			case "hardlink":
				bloodMust(t, os.Link(path, path+".other"), "link body")
			case "symlink", "directory":
				bloodMust(t, os.Rename(path, path+".original"), "set body aside")
				if shape == "symlink" {
					bloodMust(t, os.Symlink(path+".original", path), "link body")
				} else {
					bloodMust(t, os.Mkdir(path, 0700), "create directory")
				}
			}
			client, _ = openBloodBodies(t, dir)
			if shape == "after-open" {
				fixture()
			}
			before, err := os.Lstat(path)
			bloodMust(t, err, "before mutation")
			if shape != "untracked" {
				if err := deleteBloodBody(t, client, "key"); err == nil {
					t.Error("acknowledged deletion without proof of ownership")
				}
			}
			_, err = client.PutObject(ctx, &s3.PutObjectInput{
				Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("new"),
			}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
			if err == nil {
				t.Error("overwrote unowned file")
			}
			after, err := os.Lstat(path)
			bloodMust(t, err, "preserve substituted file")
			bloodCheck(t, os.SameFile(before, after), "unowned path replaced")
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "other") == "untouched", "lost unrelated key")
			if shape != "untracked" {
				head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
				bloodMust(t, err, "ownership refusal lost metadata")
				bloodCheck(t, aws.ToInt64(head.ContentLength) == 5, "changed metadata")
			}
		})
	}
}

// Keep canonical files readable and inspectable. Deny the rename/link that
// follows the durable metadata commit without substituting a different owner.
func denyBloodBodyWrites(t *testing.T, dir string) func() {
	t.Helper()
	path := filepath.Join(dir, "bodies")
	before, err := os.Stat(path)
	bloodMust(t, err, "inspect body directory")
	restore := func() { bloodMust(t, os.Chmod(path, before.Mode().Perm()), "restore body directory") }
	bloodMust(t, os.Chmod(path, 0500), "deny body publication")
	t.Cleanup(restore)
	probe := filepath.Join(path, "permission-probe")
	if err := os.WriteFile(probe, nil, 0600); err == nil {
		bloodMust(t, os.Remove(probe), "remove permission probe")
		t.Skip("process can write to read-only directories")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	return restore
}

func TestBloodRetirementWaitsForDurableCleanup(t *testing.T) {
	dir := t.TempDir()
	client, cmd := openBloodBodies(t, dir)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodClientPut(t, ctx, client, "key", "original")
	bloodClientPut(t, ctx, client, "other", "unrelated")
	restore := denyBloodBodyWrites(t, dir)
	bloodCheck(t, deleteBloodBody(t, client, "key") != nil, "acknowledged a blocked retirement")
	pending := filepath.Join(dir, "parts", ".stow-publication")
	data, err := os.ReadFile(pending)
	bloodMust(t, err, "read recovery record")
	// A publication that still needs recovery has no coherent view to
	// serve. In particular, LIST cannot report success while GET refuses.
	once := func(o *s3.Options) { o.RetryMaxAttempts = 1 }
	if got, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket")}, once); err == nil || bloodAPIErrorCode(t, err) != "InternalError" {
		t.Errorf("listed during incomplete publication: %+v, %v", got, err)
	}
	if got, err := client.ListBuckets(ctx, &s3.ListBucketsInput{}, once); err == nil || bloodAPIErrorCode(t, err) != "InternalError" {
		t.Errorf("listed buckets during incomplete publication: %+v, %v", got, err)
	}
	// There is exactly one bounded transaction, including when the fence
	// fails repeatedly. No new publication may replace its evidence.
	for range 8 {
		bloodCheck(t, deleteBloodBody(t, client, "other") != nil, "accepted another publication")
	}
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	for range 2 {
		bloodRefuseServe(t, os.Getenv("STOW_BLOOD_APP"), "recovery", "serve", "--port=0", "--data-dir", dir)
		actual, err := os.ReadFile(pending)
		bloodMust(t, err, "preserve retirement record")
		bloodCheck(t, string(data) == string(actual), "retirement record changed")
		body, err := os.ReadFile(bloodBodyFile(dir, "key"))
		bloodMust(t, err, "preserve blocked body")
		bloodCheck(t, string(body) == "original", "blocked bytes changed")
	}
	restore()
	for range 2 {
		reopened, process := openBloodBodies(t, dir)
		bloodCheck(t, bloodClientBody(t, ctx, reopened, "bucket", "other") == "unrelated", "lost unrelated object")
		for _, path := range []string{pending, bloodBodyFile(dir, "key")} {
			_, err := os.Stat(path)
			bloodCheck(t, os.IsNotExist(err), "cleanup did not finish at %s: %v", path, err)
		}
		bloodSignalShutdown(t, process, syscall.SIGTERM)
	}
}
