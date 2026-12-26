package bloodapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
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
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "cached")
	args := []string{"serve", "--port=0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode=run-through", "--admin-token=admin-secret"}
	for _, offline := range []bool{false, true} {
		ready, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline="+strconv.FormatBool(offline))...)
		client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
		if !offline {
			bloodClientCreateBucket(t, ctx, client, "bucket")
		}
		got := bloodClientBody(t, ctx, client, "bucket", "key")
		bloodCheck(t, got == "cached", "body offline=%t: %q", offline, got)
		bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 1, "expected one cached key")
		bloodKillProcess(t, cmd)
	}
}

func bloodKillProcess(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	bloodMust(t, cmd.Process.Kill(), "kill blood process")
	_, _ = cmd.Process.Wait()
}

func bloodInspectCachedCount(t *testing.T, endpoint string) int {
	t.Helper()
	resp, err := http.Get(endpoint + "/_stow/inspect")
	bloodMust(t, err, "inspect")
	inspected, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var view struct {
		CachedKeyCount int `json:"cached_key_count"`
	}
	bloodMust(t, json.Unmarshal(inspected, &view), "decode inspect")
	return view.CachedKeyCount
}

func bloodClientCreateBucket(t *testing.T, ctx context.Context, client *s3.Client, bucket string) {
	t.Helper()
	_, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	bloodMust(t, err, "create bucket "+bucket)
}

func bloodClientPut(t *testing.T, ctx context.Context, client *s3.Client, key, body string) {
	t.Helper()
	_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader(body)})
	bloodMust(t, err, "put "+key)
}

func bloodClientBody(t *testing.T, ctx context.Context, client *s3.Client, bucket, key string) string {
	t.Helper()
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	bloodMust(t, err, "get "+key)
	data, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	return string(data)
}

func bloodWarmTTLKeys(t *testing.T, ctx context.Context, client *s3.Client) {
	t.Helper()
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("key-%d", i)
		bloodClientBody(t, ctx, client, "bucket", key)
	}
}

func bloodInspectOutboxDrained(t *testing.T, endpoint string) {
	t.Helper()
	resp, err := http.Get(endpoint + "/_stow/inspect")
	bloodMust(t, err, "inspect")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var inspect struct {
		OutboxPending  int   `json:"outbox_pending"`
		OutboxPrepared []any `json:"outbox_prepared"`
	}
	bloodMust(t, json.Unmarshal(body, &inspect), "decode inspect")
	bloodCheck(t, inspect.OutboxPending == 0, "inspect after live writes=%s", body)
	bloodCheck(t, len(inspect.OutboxPrepared) == 0, "inspect after live writes=%s", body)
}

func TestBloodCacheReopenHonorsTTLAndLimits(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("key-%d", i)
		_, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader(strings.Repeat("x", 16))})
		bloodMust(t, err, "seed "+key)
	}
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, first := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWarmTTLKeys(t, ctx, client)
	bloodKillProcess(t, first)

	fields2, second := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--cache-max-objects", "2", "--admin-token", "admin-secret")
	bloodCheck(t, bloodInspectCachedCount(t, fields2["endpoint"]) == 2, "limited reopen expected 2 cached keys")
	bloodKillProcess(t, second)
	time.Sleep(30 * time.Millisecond)

	fields3, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--cache-ttl", "10ms", "--admin-token", "admin-secret")
	client3 := s3TestClient(fields3["endpoint"], fields3["access_key"], fields3["secret_key"])
	_, err := client3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key-0")})
	bloodCheck(t, err != nil, "expired cached object survived reopen")
	bloodCheck(t, bloodInspectCachedCount(t, fields3["endpoint"]) == 0, "expired reopen expected 0 cached keys")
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
	env := append(bloodRunThroughEnv(upstreamURL), "STOW_CACHE_MAX_OBJECTS=2", "STOW_OFFLINE=true", "STOW_CACHE_DIR="+t.TempDir())
	cache := t.TempDir()
	cmd := exec.Command(binary, "prewarm", "--bucket", "bucket", "--keys", "k1,k2,k3,k4,k5", "--data-dir", t.TempDir(), "--cache-dir", cache, "--offline=false")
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
	_, err = os.Stat(filepath.Join(cache, "state.json"))
	bloodMust(t, err, "explicit prewarm cache directory")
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

func TestBloodCacheRejectsInvalidEnvironment(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for key, value := range map[string]string{
		"STOW_OFFLINE": "sometimes", "STOW_REVALIDATE": "invalid", "STOW_CACHE_TTL": "4x",
		"STOW_CACHE_MAX_BYTES": "-1", "STOW_CACHE_MAX_OBJECTS": "lots", "STOW_POLICY": "typo", "STOW_UPSTREAM_ADDRESSING": "invalid",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			bloodRefuseServe(t, binary, key, "serve", "--mode=run-through", "--port=0", "--data-dir", t.TempDir())
			bloodRefuseServe(t, binary, key, "prewarm", "--bucket=bucket", "--keys=key", "--data-dir", t.TempDir())
		})
	}
}

func TestBloodCacheUpstreamRedirects(t *testing.T) {
	var foreign, loops, unexpected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		foreign.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(other.Close)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bucket/moved":
			http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
		case "/next":
			http.Redirect(w, r, "http://"+r.Host+"/object", http.StatusPermanentRedirect)
		case "/bucket/foreign":
			http.Redirect(w, r, other.URL+"/object", http.StatusTemporaryRedirect)
		case "/bucket/loop":
			loops.Add(1)
			http.Redirect(w, r, "/bucket/loop", http.StatusPermanentRedirect)
		case "/bucket/rewrite":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case "/object":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") == "" || r.Header.Get("X-Amz-Security-Token") != "test-token" {
				t.Errorf("redirect lost method or request credentials")
			}
			w.Header().Set("ETag", `"object"`)
			_, _ = io.WriteString(w, "redirected")
		default:
			unexpected.Add(1)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(provider.Close)
	env := append(bloodRunThroughEnv(provider.URL), "STOW_SESSION_TOKEN=test-token")
	ready, _ := startTestBlood(t, env, "serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir())
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	got := bloodClientBody(t, t.Context(), client, "bucket", "moved")
	bloodCheck(t, got == "redirected", "same-origin response %q", got)
	for _, key := range []string{"foreign", "loop", "rewrite"} {
		resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/" + key})
		bloodCheck(t, resp.StatusCode >= 400, "unexpected success on %s: %s", key, resp.Status)
	}
	bloodCheck(t, foreign.Load() == 0 && unexpected.Load() == 0 && loops.Load() == 10,
		"redirects: foreign=%d unexpected=%d loop=%d", foreign.Load(), unexpected.Load(), loops.Load())
}

func TestBloodCacheLiveWritesReuseRecordedUpstreamProvenance(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "upstream-v1")
	fields, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--allow-live-writes", "--admin-token", "admin-secret")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodClientPut(t, ctx, client, "key", "local-v1")
	bloodClientPut(t, ctx, client, "key", "local-v2")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "local-v2", "upstream after puts")
	_, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
	bloodMust(t, err, "live delete")
	_, err = up.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
	bloodCheck(t, err != nil, "upstream object survived live delete")
	bloodClientPut(t, ctx, client, "key", "local-v3")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "local-v3", "upstream after recreate")
	bloodInspectOutboxDrained(t, fields["endpoint"])
}

func TestBloodCacheOversizeHeadAndPrewarm(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	var fetched atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := "abc"
		if r.URL.Path == "/bucket/big" {
			value = "oversize"
			if r.Method == http.MethodGet {
				fetched.Add(1)
			}
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(value)))
		w.Header().Set("ETag", `"`+value+`"`)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, value)
		}
	}))
	t.Cleanup(provider.Close)
	data, cache := t.TempDir(), t.TempDir()
	env := append(bloodRunThroughEnv(provider.URL), "STOW_CACHE_MAX_BYTES=4")
	ready, cmd := startTestBlood(t, env, "serve", "--port=0", "--mode=run-through", "--data-dir", data, "--cache-dir", cache)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "small") == "abc", "small body")
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodHead, path: "/bucket/big"})
	bloodCheck(t, resp.StatusCode == 200 && resp.ContentLength == 8 && fetched.Load() == 0, "HEAD %s length=%d GETs=%d", resp.Status, resp.ContentLength, fetched.Load())
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "big") == "oversize" && fetched.Load() == 1, "oversize GET")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)

	prewarm := exec.Command(binary, "prewarm", "--data-dir", data, "--cache-dir", cache, "--bucket", "bucket", "--keys", "big")
	prewarm.Env = append(envWithout("STOW_"), env...)
	raw, err := prewarm.CombinedOutput()
	bloodCheck(t, err != nil && strings.Contains(string(raw), `"failed":1`) && fetched.Load() == 1, "oversize prewarm: %v %s GETs=%d", err, raw, fetched.Load())
	ready, _ = startTestBlood(t, env, "serve", "--port=0", "--mode=run-through", "--offline", "--data-dir", data, "--cache-dir", cache)
	resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/small"})
	bloodCheck(t, resp.StatusCode == 200 && body == "abc", "unrelated small object was evicted: %s %s", resp.Status, body)
	resp, _ = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/big"})
	bloodCheck(t, resp.StatusCode == 404 && fetched.Load() == 1, "oversize offline: %s GETs=%d", resp.Status, fetched.Load())
}

func TestBloodRunThroughBoundedList(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	for _, key := range []string{"a", "b", "c/1", "c/2", "d", "e", "f"} {
		bloodClientPut(t, ctx, up, key, "upstream")
	}
	target, err := url.Parse(endpoint)
	bloodMust(t, err, "parse endpoint")
	backend := httputil.NewSingleHostReverseProxy(target)
	var calls, unbounded atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		size, err := strconv.Atoi(query.Get("max-keys"))
		if err != nil || size < 1 || size > 3 || query.Get("delimiter") != "/" {
			unbounded.Add(1)
		}
		calls.Add(1)
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	ready, _ := startTestBlood(t, bloodRunThroughEnv(proxy.URL), "serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir())
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodClientPut(t, ctx, client, "b", "local")
	bloodClientPut(t, ctx, client, "g", "local")
	buckets, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
	bloodMust(t, err, "list run-through buckets")
	bloodCheck(t, len(buckets.Buckets) == 1 && aws.ToString(buckets.Buckets[0].Name) == "bucket" && calls.Load() == 0,
		"ListBuckets must use only the local store: buckets=%v upstream calls=%d", buckets.Buckets, calls.Load())
	in := &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Delimiter: aws.String("/"), MaxKeys: aws.Int32(2)}
	var keys []string
	for page := 1; ; page++ {
		bloodCheck(t, page <= 4, "pagination did not finish: %v", keys)
		result, err := client.ListObjectsV2(ctx, in)
		bloodMust(t, err, "merged listing")
		bloodCheck(t, calls.Load() == int32(page) && unbounded.Load() == 0, "page %d: upstream calls=%d unbounded=%d", page, calls.Load(), unbounded.Load())
		for _, prefix := range result.CommonPrefixes {
			keys = append(keys, aws.ToString(prefix.Prefix))
		}
		for _, object := range result.Contents {
			key := aws.ToString(object.Key)
			bloodCheck(t, key != "b" || aws.ToInt64(object.Size) == 5, "upstream replaced local metadata")
			keys = append(keys, key)
		}
		if !aws.ToBool(result.IsTruncated) {
			break
		}
		in.ContinuationToken = result.NextContinuationToken
	}
	bloodCheck(t, strings.Join(keys, ",") == "a,b,c/,d,e,f,g", "merged keys: %v", keys)
}

func TestBloodCacheDirectoryExclusion(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	endpoint, _ := startTestUpstream(t)
	t.Setenv("STOW_ENDPOINT", endpoint)
	t.Setenv("STOW_ACCESS_KEY_ID", "AK")
	t.Setenv("STOW_SECRET_ACCESS_KEY", "SK")
	data, cache := t.TempDir(), t.TempDir()
	serve := []string{"serve", "--port=0", "--mode=run-through", "--offline"}
	warm := []string{"prewarm", "--offline", "--bucket=bucket", "--keys=key"}
	_, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), append(serve, "--data-dir", data, "--cache-dir", cache)...)
	bloodRefuseServe(t, binary, "in use", append(serve, "--data-dir", t.TempDir(), "--cache-dir", cache)...)
	bloodRefuseServe(t, binary, "in use", append(warm, "--data-dir", t.TempDir(), "--cache-dir", cache)...)
	bloodRefuseServe(t, binary, "in use", append(warm, "--data-dir", data, "--cache-dir", t.TempDir())...)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodRefuseServe(t, binary, "in use", append(serve, "--data-dir", data, "--cache-dir", data)...)
}

func TestBloodCacheInvalidationFailure(t *testing.T) {
	ctx := t.Context()
	for _, method := range []string{http.MethodDelete, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			endpoint, creds := startTestUpstream(t)
			up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
			bloodClientCreateBucket(t, ctx, up, "bucket")
			bloodClientPut(t, ctx, up, "key", "original")
			cache := t.TempDir()
			ready, client := bloodLiveServer(t, endpoint, t.TempDir(), cache)
			bloodClientCreateBucket(t, ctx, client, "bucket")
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "original", "failed warmup")
			if method == http.MethodGet {
				_, err := up.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
				bloodMust(t, err, "delete upstream")
			}
			restore := bloodBlockSnapshot(t, cache)
			req := bloodS3Request{method: method, path: "/bucket/key"}
			resp, body := bloodSignedRequest(t, ready, req)
			restore()
			bloodCheck(t, resp.StatusCode == 500 && strings.Contains(body, "InternalError"), "cache failure: %s %s", resp.Status, body)
			bloodInspectOutboxDrained(t, ready["endpoint"])
			if method == http.MethodDelete {
				bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "original", "propagated despite cache failure")
			}
			resp, _ = bloodSignedRequest(t, ready, req)
			bloodCheck(t, resp.StatusCode == 204 || (method == http.MethodGet && resp.StatusCode == 404), "retry: %s", resp.Status)
			bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 0, "stale entry retained")
		})
	}
}

func TestBloodCacheReplacementRequiresInvalidation(t *testing.T) {
	ctx := t.Context()
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "cached")
	cache := t.TempDir()
	ready, client := bloodLiveServer(t, endpoint, t.TempDir(), cache)
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "cached", "failed warmup")
	restore := bloodBlockSnapshot(t, cache)
	bloodCheckCommittedFailure(t, ready)
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "local", "published object is missing")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "cached", "propagated before invalidating")
	restore()
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	bloodInspectOutboxDrained(t, ready["endpoint"])
	bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 0, "stale cache retained")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "local", "wrong remote version")
}
