package conformance_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/internal/auth"
	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func TestNativeReadbackLoopback(t *testing.T) {
	if app := os.Getenv("STOW_BLOOD_APP"); app == "" || filepath.Base(app) == "stow-blood-plain" {
		t.Skip("set STOW_BLOOD_APP to the full CLI")
	}
	store := storage.NewMemoryStore()
	if err := store.CreateBucket(t.Context(), "bucket"); err != nil {
		t.Fatal(err)
	}
	server := startPairServer(t, store, auth.Credentials{AccessKeyID: pairAccessKey, SecretAccessKey: pairSecretKey})
	config := runthrough.UpstreamConfig{Endpoint: "http://" + server.Addr(), AccessKey: pairAccessKey, SecretKey: pairSecretKey, Region: testRegion, Bucket: "bucket"}
	t.Run("refuse existing key", func(t *testing.T) {
		const key = "synthetic/custom/run/existing"
		ctx := t.Context()
		original, err := store.PutObject(ctx, config.Bucket, key, bytes.NewBufferString("original"), storage.PutOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, adapter := liveAdapter(t, ctx, config, key)
		if _, err := adapter.PutObject(ctx, config.Bucket, key, bytes.NewBufferString("replacement"), storage.PutOptions{}); err == nil {
			t.Fatal("mirror accepted an occupied key")
		}
		current, err := store.HeadObject(ctx, config.Bucket, key)
		if err != nil || current.ETag != original.ETag {
			t.Fatal("mirror changed the existing object")
		}
	})
	// This server explicitly refuses conditional DELETE. Check that cleanup
	// fails closed and never follows with an unconditional delete.
	const key = "synthetic/custom/run/1"
	ctx := t.Context()
	upstream, adapter := liveAdapter(t, ctx, config, key)
	want := mirrorObject(t, ctx, adapter, liveObjectExpectation{bucket: config.Bucket, key: key, body: []byte("loopback payload")})
	assertNativeReadback(t, ctx, config, want)
	if err := removeAndVerifyLiveObject(ctx, upstream, config.Bucket, key, want.etag); err == nil || !strings.Contains(err.Error(), "NotImplemented") {
		t.Fatalf("expected conditional cleanup refusal: %v", err)
	}
	assertLiveObject(t, ctx, upstream, want)
}

// Start with empty local storage and no inherited policy, credentials or outbox.
// CreateBucket is local in run-through mode; only the existing key is fetched.
func assertNativeReadback(t *testing.T, ctx context.Context, c runthrough.UpstreamConfig, want liveObjectExpectation) {
	t.Helper()
	cmd := exec.CommandContext(ctx, os.Getenv("STOW_BLOOD_APP"), "serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
	cmd.Env = []string{"STOW_ENDPOINT=" + c.Endpoint, "STOW_ACCESS_KEY_ID=" + c.AccessKey, "STOW_SECRET_ACCESS_KEY=" + c.SecretKey, "STOW_SESSION_TOKEN=" + c.SessionToken, "STOW_REGION=" + c.Region, "STOW_BUCKET=" + c.Bucket}
	client := startBloodApp(t, cmd).Client
	bucket, key := aws.String(want.bucket), aws.String(want.key)
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: bucket}); err != nil {
		t.Fatal("native local bucket initialization failed")
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: key})
	if err != nil {
		t.Fatal("native GET failed")
	}
	defer got.Body.Close()
	data, err := io.ReadAll(io.LimitReader(got.Body, int64(len(want.body))+1))
	if err != nil || !bytes.Equal(data, want.body) || aws.ToString(got.ETag) != want.etag || aws.ToString(got.ContentType) != "text/plain" {
		t.Fatal("native GET content or metadata mismatch")
	}
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: key})
	if err != nil || aws.ToString(head.ETag) != want.etag || aws.ToInt64(head.ContentLength) != int64(len(want.body)) || aws.ToString(head.ContentType) != "text/plain" {
		t.Fatal("native HEAD metadata mismatch")
	}
}
