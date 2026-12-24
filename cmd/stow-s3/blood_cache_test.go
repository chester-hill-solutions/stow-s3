package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func bloodRunThroughEnv(upstreamURL string) []string {
	return []string{
		"STOW_ENDPOINT=" + upstreamURL, "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK",
	}
}

func TestBloodCacheReopenServesCachedObject(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	if _, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("cached")}); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, first := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(body) != "cached" {
		t.Fatalf("first body=%q", body)
	}
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = first.Process.Wait()

	fields2, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--admin-token", "admin-secret")
	client2 := s3TestClient(fields2["endpoint"], fields2["access_key"], fields2["secret_key"])
	got2, err := client2.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
	if err != nil {
		t.Fatalf("offline cached get after restart: %v", err)
	}
	body2, _ := io.ReadAll(got2.Body)
	_ = got2.Body.Close()
	if string(body2) != "cached" {
		t.Fatalf("reopened body=%q", body2)
	}
	resp, err := http.Get(fields2["endpoint"] + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	inspected, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var view struct {
		CachedKeyCount int `json:"cached_key_count"`
	}
	if err := json.Unmarshal(inspected, &view); err != nil || view.CachedKeyCount != 1 {
		t.Fatalf("inspect after restart=%s err=%v", inspected, err)
	}
}

func TestBloodCacheReopenHonorsTTLAndLimits(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("key-%d", i)
		if _, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader(strings.Repeat("x", 16))}); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, first := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("key-%d", i)
		got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key)})
		if err != nil {
			t.Fatalf("warm %s: %v", key, err)
		}
		_, _ = io.Copy(io.Discard, got.Body)
		_ = got.Body.Close()
	}
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = first.Process.Wait()

	fields2, second := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--cache-max-objects", "2", "--admin-token", "admin-secret")
	resp, err := http.Get(fields2["endpoint"] + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	inspected, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var view struct {
		CachedKeyCount int `json:"cached_key_count"`
	}
	if err := json.Unmarshal(inspected, &view); err != nil || view.CachedKeyCount != 2 {
		t.Fatalf("limited inspect=%s err=%v want 2 keys", inspected, err)
	}
	if err := second.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = second.Process.Wait()
	time.Sleep(30 * time.Millisecond)

	fields3, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--cache-ttl", "10ms", "--admin-token", "admin-secret")
	client3 := s3TestClient(fields3["endpoint"], fields3["access_key"], fields3["secret_key"])
	if _, err := client3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key-0")}); err == nil {
		t.Fatal("expired cached object survived reopen")
	}
	resp3, err := http.Get(fields3["endpoint"] + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	inspected3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if err := json.Unmarshal(inspected3, &view); err != nil || view.CachedKeyCount != 0 {
		t.Fatalf("expired inspect=%s err=%v want 0 keys", inspected3, err)
	}
}

func TestBloodCacheMirrorWriteGateHonorsUpstreamScope(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	env := append(bloodRunThroughEnv(upstreamURL), "STOW_POLICY=mirrorWrites")
	fields, _ := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatalf("bucket create under mirrorWrites without consent: %v", err)
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local")}); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("mirrorWrites write without consent err=%v", err)
	}

	filteredEnv := append(bloodRunThroughEnv(upstreamURL), "STOW_POLICY=mirrorWrites", "STOW_BUCKET=other")
	fields2, _ := startTestBlood(t, filteredEnv, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret")
	client2 := s3TestClient(fields2["endpoint"], fields2["access_key"], fields2["secret_key"])
	if _, err := client2.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatalf("bucket create under filtered mirrorWrites: %v", err)
	}
	if _, err := client2.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local")}); err != nil {
		t.Fatalf("filtered mirrorWrites local write: %v", err)
	}
	offlineEnv := append(bloodRunThroughEnv(upstreamURL), "STOW_POLICY=mirrorWrites")
	fields3, _ := startTestBlood(t, offlineEnv, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--offline", "--admin-token", "admin-secret")
	client3 := s3TestClient(fields3["endpoint"], fields3["access_key"], fields3["secret_key"])
	if _, err := client3.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatalf("bucket create under offline mirrorWrites: %v", err)
	}
	if _, err := client3.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local")}); err != nil {
		t.Fatalf("offline mirrorWrites local write: %v", err)
	}
}

func TestBloodCachePrewarmReportMatchesBoundedCache(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		key := fmt.Sprintf("k%d", i)
		if _, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("payload " + key)}); err != nil {
			t.Fatal(err)
		}
	}
	env := append(bloodRunThroughEnv(upstreamURL), "STOW_CACHE_MAX_OBJECTS=2")
	cmd := exec.Command(binary, "prewarm", "--bucket", "bucket", "--keys", "k1,k2,k3,k4,k5", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
	cmd.Env = append(envWithout("STOW_"), env...)
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("prewarm with evicted keys succeeded: %s", output)
	}
	var report struct {
		Warmed  int `json:"warmed"`
		Failed  int `json:"failed"`
		Skipped int `json:"skipped"`
		Results []struct {
			Key    string `json:"key"`
			Cached bool   `json:"cached"`
			Reason string `json:"reason"`
		} `json:"results"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, string(output)), &report); err != nil {
		t.Fatalf("prewarm output=%s err=%v", output, err)
	}
	if report.Warmed != 2 || report.Failed != 3 || report.Skipped != 0 || len(report.Results) != 5 {
		t.Fatalf("prewarm report=%s", output)
	}
	for i, result := range report.Results {
		wantKey := fmt.Sprintf("k%d", i+1)
		if result.Key != wantKey {
			t.Fatalf("result %d key=%q want %q", i, result.Key, wantKey)
		}
		if !result.Cached && result.Reason == "" {
			t.Fatalf("uncached result missing reason: %+v", result)
		}
	}
}

func TestBloodCacheLiveWritesReuseRecordedUpstreamProvenance(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	if _, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("upstream-v1")}); err != nil {
		t.Fatal(err)
	}
	fields, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--allow-live-writes", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local-v1")}); err != nil {
		t.Fatalf("first live put: %v", err)
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local-v2")}); err != nil {
		t.Fatalf("second live put: %v", err)
	}
	upstreamBody := func() string {
		got, err := up.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
		if err != nil {
			t.Fatalf("upstream get: %v", err)
		}
		data, _ := io.ReadAll(got.Body)
		_ = got.Body.Close()
		return string(data)
	}
	if got := upstreamBody(); got != "local-v2" {
		t.Fatalf("upstream after puts=%q", got)
	}
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")}); err != nil {
		t.Fatalf("live delete: %v", err)
	}
	if _, err := up.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")}); err == nil {
		t.Fatal("upstream object survived live delete")
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local-v3")}); err != nil {
		t.Fatalf("put after delete: %v", err)
	}
	if got := upstreamBody(); got != "local-v3" {
		t.Fatalf("upstream after recreate=%q", got)
	}
	resp, err := http.Get(fields["endpoint"] + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var inspect struct {
		OutboxPending  int   `json:"outbox_pending"`
		OutboxPrepared []any `json:"outbox_prepared"`
	}
	if err := json.Unmarshal(body, &inspect); err != nil || inspect.OutboxPending != 0 || len(inspect.OutboxPrepared) != 0 {
		t.Fatalf("inspect after live writes=%s err=%v", body, err)
	}
}
