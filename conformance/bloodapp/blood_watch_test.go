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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type bloodWatchView struct {
	CachedKeyCount int  `json:"cached_key_count"`
	WatchEnabled   bool `json:"watch_enabled"`
	WatchScans     int  `json:"watch_scans"`
	WatchEntries   int  `json:"watch_entries"`
	WatchChanged   int  `json:"watch_changed"`
	WatchDeleted   int  `json:"watch_deleted"`
	WatchPrefetch  int  `json:"watch_prefetch_ok"`
	WatchTrustHits int  `json:"watch_trust_hits"`
}

func bloodWaitUntil(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition not met before deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func bloodListKeys(t *testing.T, ctx context.Context, client *s3.Client, bucket string) []string {
	t.Helper()
	out, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket)})
	bloodMust(t, err, "list objects")
	keys := make([]string, 0, len(out.Contents))
	for _, item := range out.Contents {
		keys = append(keys, aws.ToString(item.Key))
	}
	return keys
}

func bloodWatchInspect(t *testing.T, endpoint string) bloodWatchView {
	t.Helper()
	resp, err := http.Get(endpoint + "/_stow/inspect")
	bloodMust(t, err, "inspect")
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	bloodMust(t, err, "read inspect")
	var view bloodWatchView
	bloodMust(t, json.Unmarshal(body, &view), "decode inspect")
	return view
}

func TestBloodUpstreamWatchIndexesListsChangesAndDeletes(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "docs/a.txt", "alpha")
	bloodClientPut(t, ctx, up, "other.txt", "beta")
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "50ms")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	endpoint := fields["endpoint"]
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		return view.WatchScans >= 1 && view.WatchEntries == 2
	})
	bloodWaitUntil(t, 5*time.Second, func() bool { return len(bloodListKeys(t, ctx, client, "bucket")) == 2 })
	view := bloodWatchInspect(t, endpoint)
	bloodCheck(t, view.CachedKeyCount == 0 && view.WatchEnabled && view.WatchScans >= 1 && view.WatchEntries == 2, "watch view=%+v", view)
	body := bloodClientBody(t, ctx, client, "bucket", "other.txt")
	bloodCheck(t, body == "beta", "cached body=%q", body)
	bloodClientPut(t, ctx, up, "docs/b.txt", "new")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		if view.WatchEntries != 3 {
			return false
		}
		for _, key := range bloodListKeys(t, ctx, client, "bucket") {
			if key == "docs/b.txt" {
				return true
			}
		}
		return false
	})
	_, err := up.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bucket"), Key: aws.String("other.txt")})
	bloodMust(t, err, "delete upstream")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		if view.WatchDeleted < 1 || view.CachedKeyCount != 0 {
			return false
		}
		for _, key := range bloodListKeys(t, ctx, client, "bucket") {
			if key == "other.txt" {
				return false
			}
		}
		return true
	})
	view = bloodWatchInspect(t, endpoint)
	bloodCheck(t, view.WatchChanged >= 3 && view.WatchDeleted >= 1, "watch counters=%+v", view)
}

func TestBloodUpstreamWatchPersistsIndexAndPrefetches(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "a.txt", "alpha")
	bloodClientPut(t, ctx, up, "b.txt", "beta")
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, first := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "50ms", "--upstream-watch-prefetch")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, fields["endpoint"])
		return view.WatchEntries == 2 && view.WatchScans >= 1 && view.CachedKeyCount == 2 && view.WatchPrefetch >= 2
	})
	bloodKillProcess(t, first)
	fields2, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--upstream-watch", "--admin-token", "admin-secret")
	client2 := s3TestClient(fields2["endpoint"], fields2["access_key"], fields2["secret_key"])
	bloodCheck(t, len(bloodListKeys(t, ctx, client2, "bucket")) == 2, "offline watched listing")
	body := bloodClientBody(t, ctx, client2, "bucket", "a.txt")
	bloodCheck(t, body == "alpha", "offline prefetched body=%q", body)
	view := bloodWatchInspect(t, fields2["endpoint"])
	bloodCheck(t, view.WatchEnabled && view.WatchEntries == 2 && view.CachedKeyCount == 2, "offline watch view=%+v", view)
	_, err := client2.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String("bucket")})
	bloodMust(t, err, "delete prefetched bucket")
	bloodClientCreateBucket(t, ctx, client2, "bucket")
	_, err = client2.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String("a.txt")})
	bloodCheck(t, err != nil, "old cache hit in recreated bucket")
	view = bloodWatchInspect(t, fields2["endpoint"])
	bloodCheck(t, view.WatchEntries == 0 && view.CachedKeyCount == 0, "retained old bucket view=%+v", view)
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "a.txt") == "alpha", "local deletion affected the origin")
}

func TestBloodUpstreamWatchPrefixScopeAndValidation(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "docs/a.txt", "alpha")
	bloodClientPut(t, ctx, up, "other.txt", "beta")
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fields, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "50ms", "--upstream-watch-prefix", "docs/")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	endpoint := fields["endpoint"]
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		return view.WatchScans >= 1 && view.WatchEntries == 1
	})
	root := bloodListKeys(t, ctx, client, "bucket")
	bloodCheck(t, len(root) == 2, "root listing=%v", root)
	docs, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String("docs/")})
	bloodMust(t, err, "list docs")
	bloodCheck(t, len(docs.Contents) == 1 && aws.ToString(docs.Contents[0].Key) == "docs/a.txt", "docs listing=%+v", docs.Contents)
	binary := os.Getenv("STOW_BLOOD_APP")
	cmd := exec.Command(binary, "serve", "--upstream-watch", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
	cmd.Env = envWithout("STOW_")
	output, err := cmd.CombinedOutput()
	bloodCheck(t, err != nil && strings.Contains(string(output), "--upstream-watch requires --mode run-through"), "validation output=%q err=%v", output, err)
	cmd = exec.Command(binary, "serve", "--upstream-watch-trust", "1s", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
	cmd.Env = envWithout("STOW_")
	output, err = cmd.CombinedOutput()
	bloodCheck(t, err != nil && strings.Contains(string(output), "--upstream-watch-trust requires --upstream-watch"), "trust validation output=%q err=%v", output, err)
}

func TestBloodUpstreamWatchOfflineScopeChange(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	local, proc := openBloodBodies(t, dir)
	for _, name := range []string{"bucket", "denied"} {
		bloodClientCreateBucket(t, t.Context(), local, name)
	}
	bloodKillProcess(t, proc)
	index := filepath.Join(cache, "upstream-index.json")
	const saved = `{"version":1,"scopes":[
		{"bucket":"bucket","prefix":"","complete":true,"entries":[{"key":"other/old","last_modified":"2026-01-01T00:00:00Z"}]},
		{"bucket":"bucket","prefix":"docs/","complete":true,"entries":[{"key":"docs/current","last_modified":"2026-01-01T00:00:00Z"}]},
		{"bucket":"gone","prefix":"docs/","complete":true,"entries":[{"key":"docs/missing","last_modified":"2026-01-01T00:00:00Z"}]},
		{"bucket":"denied","prefix":"docs/","complete":true,"entries":[{"key":"docs/filtered","last_modified":"2026-01-01T00:00:00Z"}]}]}`
	bloodMust(t, os.WriteFile(index, []byte(saved), 0600), "seed watch scopes")
	var calls atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(origin.Close)
	env := append(bloodRunThroughEnv(origin.URL), "STOW_BUCKET=bucket")
	for range 2 {
		ready, cmd := startTestBlood(t, env, "serve", "--port=0", "--data-dir", dir, "--cache-dir", cache,
			"--mode=run-through", "--offline", "--upstream-watch", "--upstream-watch-prefix=docs/", "--admin-token=admin-secret")
		client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
		view := bloodWatchInspect(t, ready["endpoint"])
		root := bloodListKeys(t, t.Context(), client, "bucket")
		bloodCheck(t, view.WatchEntries == 1 && len(root) == 0, "stale scopes on first request: %+v root=%v", view, root)
		checkWatchWalk(t, client, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String("docs/"), MaxKeys: aws.Int32(1)}, []string{"docs/current"})
		bloodKillProcess(t, cmd)
	}
	raw, err := os.ReadFile(index)
	bloodMust(t, err, "read pruned index")
	var doc struct {
		Scopes []struct{ Bucket, Prefix string }
	}
	bloodMust(t, json.Unmarshal(raw, &doc), "decode pruned index")
	bloodCheck(t, len(doc.Scopes) == 1 && doc.Scopes[0].Bucket == "bucket" && doc.Scopes[0].Prefix == "docs/", "pruned scopes=%+v", doc.Scopes)
	bloodCheck(t, calls.Load() == 0, "offline origin calls=%d", calls.Load())
}

func TestBloodUpstreamWatchBucketLifetime(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	local, proc := openBloodBodies(t, dir)
	for _, name := range []string{"bucket", "kept"} {
		bloodClientCreateBucket(t, t.Context(), local, name)
	}
	_, err := local.PutObject(t.Context(), &s3.PutObjectInput{Bucket: aws.String("kept"), Key: aws.String("local"), Body: strings.NewReader("body")})
	bloodMust(t, err, "seed retained bucket")
	bloodKillProcess(t, proc)
	index := filepath.Join(cache, "upstream-index.json")
	const saved = `{"version":1,"scopes":[
		{"bucket":"bucket","prefix":"docs/","complete":true,"entries":[{"key":"docs/old","last_modified":"2026-01-01T00:00:00Z"}]},
		{"bucket":"kept","prefix":"docs/","complete":true,"entries":[{"key":"docs/other","last_modified":"2026-01-01T00:00:00Z"}]}]}`
	bloodMust(t, os.WriteFile(index, []byte(saved), 0600), "seed bucket scopes")
	var calls atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(origin.Close)
	for i := range 2 {
		ready, cmd := startTestBlood(t, bloodRunThroughEnv(origin.URL), "serve", "--port=0", "--data-dir", dir,
			"--cache-dir", cache, "--mode=run-through", "--offline", "--upstream-watch", "--upstream-watch-prefix=docs/")
		client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
		walk := func(bucket string, want ...string) {
			t.Helper()
			checkWatchWalk(t, client, &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: aws.String("docs/"), MaxKeys: aws.Int32(1)}, want)
		}
		if i == 0 {
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			walk("bucket", "docs/old")
			_, err := client.DeleteBucket(t.Context(), &s3.DeleteBucketInput{Bucket: aws.String("kept")})
			bloodCheck(t, bloodAPIErrorCode(t, err) == "BucketNotEmpty", "deleted nonempty bucket: %v", err)
			_, err = client.DeleteBucket(t.Context(), &s3.DeleteBucketInput{Bucket: aws.String("bucket")})
			bloodMust(t, err, "remove local bucket")
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
		}
		walk("bucket")
		walk("kept", "docs/other")
		bloodKillProcess(t, cmd)
	}
	bloodCheck(t, calls.Load() == 0, "offline origin calls=%d", calls.Load())
}

func TestBloodUpstreamWatchTrustSkipsUpstreamHead(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "a.txt", "alpha")
	target, err := url.Parse(upstreamURL)
	bloodMust(t, err, "parse upstream")
	proxy := httputil.NewSingleHostReverseProxy(target)
	var headCount atomic.Int64
	upstreamProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.HasSuffix(r.URL.Path, "/a.txt") {
			headCount.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(upstreamProxy.Close)
	env := []string{
		"STOW_ENDPOINT=" + upstreamProxy.URL, "STOW_ACCESS_KEY_ID=" + upstreamCreds.AccessKeyID,
		"STOW_SECRET_ACCESS_KEY=" + upstreamCreds.SecretAccessKey,
	}
	fields, _ := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "50ms", "--upstream-watch-prefetch", "--upstream-watch-trust", "10s")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	endpoint := fields["endpoint"]
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		return view.WatchScans >= 1 && view.WatchEntries == 1 && view.CachedKeyCount == 1 && view.WatchPrefetch >= 1
	})
	before := headCount.Load()
	trustBefore := bloodWatchInspect(t, endpoint).WatchTrustHits
	for i := 0; i < 5; i++ {
		body := bloodClientBody(t, ctx, client, "bucket", "a.txt")
		bloodCheck(t, body == "alpha", "trusted cached body=%q", body)
	}
	after := headCount.Load()
	bloodCheck(t, after == before, "trusted cached GET issued %d upstream HEAD requests", after-before)
	trustAfter := bloodWatchInspect(t, endpoint).WatchTrustHits
	bloodCheck(t, trustAfter-trustBefore == 5, "trust hits delta=%d want 5", trustAfter-trustBefore)
}

func TestBloodUpstreamWatchPaginatesLargeListing(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	for i := 0; i < 1001; i++ {
		key := fmt.Sprintf("k%04d", i)
		_, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String(key), Body: strings.NewReader("x")})
		bloodMust(t, err, "seed "+key)
	}
	fields, _ := startTestBlood(t, bloodRunThroughEnv(upstreamURL), "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "50ms")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	endpoint := fields["endpoint"]
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 8*time.Second, func() bool {
		view := bloodWatchInspect(t, endpoint)
		return view.WatchScans >= 1 && view.WatchEntries == 1001
	})
	pager := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: aws.String("bucket")})
	listed := 0
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		bloodMust(t, err, "list page")
		listed += len(page.Contents)
	}
	bloodCheck(t, listed == 1001, "paginated listing=%d", listed)
}

func TestBloodUpstreamWatchWalks(t *testing.T) {
	origin, creds := startTestUpstream(t)
	up := s3TestClient(origin, creds.AccessKeyID, creds.SecretAccessKey)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	const prefix = "docs/sub/"
	var keys []string
	for i := range 14 {
		key := fmt.Sprintf("%sa%d", prefix, i)
		if i >= 10 {
			key = fmt.Sprintf("%sbranch%d/%d", prefix, i%2, i)
		}
		keys = append(keys, key)
		bloodClientPut(t, ctx, up, key, "original")
	}
	slices.Sort(keys)
	bloodClientPut(t, ctx, up, "docs/other", "outside")
	target, err := url.Parse(origin)
	bloodMust(t, err, "parse origin")
	proxy := httputil.NewSingleHostReverseProxy(target)
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	for _, overlap := range []bool{false, true} {
		for run := range 3 {
			t.Run(fmt.Sprintf("overlap=%t/run=%d", overlap, run), func(t *testing.T) {
				args := []string{"serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "100ms", "--upstream-watch-prefix", "docs/"}
				want := 15
				if overlap {
					args = append(args, "--upstream-watch-prefix", prefix)
					want += len(keys)
				}
				for _, offline := range []bool{false, true} {
					before := calls.Load()
					if offline {
						args = append(args, "--offline")
					}
					fields, proc := startTestBlood(t, bloodRunThroughEnv(server.URL), args...)
					client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
					if !offline {
						bloodClientCreateBucket(t, ctx, client, "bucket")
					}
					bloodWaitUntil(t, 5*time.Second, func() bool {
						return bloodWatchInspect(t, fields["endpoint"]).WatchEntries == want
					})
					for _, width := range []int{1, 2, 3, 8} {
						for _, delim := range []string{"", "/"} {
							t.Run(fmt.Sprintf("offline=%t/width=%d/group=%t", offline, width, delim != ""), func(t *testing.T) {
								expected := keys
								if delim != "" {
									expected = append(slices.Clone(keys[:10]), prefix+"branch0/", prefix+"branch1/")
								}
								req := &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String(prefix), Delimiter: aws.String(delim), MaxKeys: aws.Int32(int32(width))}
								checkWatchWalk(t, client, req, expected)
							})
						}
					}
					bloodKillProcess(t, proc)
					if offline && calls.Load() != before {
						t.Fatal("offline listing contacted origin")
					}
				}
			})
		}
	}
}

func checkWatchWalk(t *testing.T, client *s3.Client, req *s3.ListObjectsV2Input, remaining []string) {
	t.Helper()
	width := int(aws.ToInt32(req.MaxKeys))
	for {
		page, err := client.ListObjectsV2(t.Context(), req)
		bloodMust(t, err, "list watched page")
		var got []string
		for _, obj := range page.Contents {
			got = append(got, aws.ToString(obj.Key))
		}
		for _, group := range page.CommonPrefixes {
			got = append(got, aws.ToString(group.Prefix))
		}
		slices.Sort(got)
		n := min(width, len(remaining))
		if !slices.Equal(got, remaining[:n]) || int(aws.ToInt32(page.KeyCount)) != n {
			t.Fatalf("after %q got %v count %d want %v", aws.ToString(req.ContinuationToken), got, aws.ToInt32(page.KeyCount), remaining[:n])
		}
		remaining = remaining[n:]
		next := ""
		if len(remaining) > 0 {
			next = got[n-1]
		}
		if aws.ToBool(page.IsTruncated) != (next != "") || aws.ToString(page.NextContinuationToken) != next {
			t.Fatalf("after %v truncated=%t next=%q want %q", got, aws.ToBool(page.IsTruncated), aws.ToString(page.NextContinuationToken), next)
		}
		if next == "" {
			return
		}
		req.ContinuationToken = page.NextContinuationToken
	}
}

func TestBloodUpstreamWatchLocalWriteDuringRefresh(t *testing.T) {
	var written atomic.Bool
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("list-type") != "2" {
			http.Error(w, "unexpected request", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("continuation-token") == "" {
			select {
			case started <- struct{}{}:
			default:
			}
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken><Contents><Key>key</Key><Size>8</Size></Contents></ListBucketResult>`)
			return
		}
		if !written.Load() {
			http.Error(w, "interrupted refresh", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>z</Key><Size>1</Size></Contents></ListBucketResult>`)
	}))
	t.Cleanup(server.Close)
	fields, _ := startTestBlood(t, bloodRunThroughEnv(server.URL), "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--admin-token", "admin-secret", "--upstream-watch", "--upstream-watch-interval", "250ms")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no refresh")
	}
	bloodClientPut(t, ctx, client, "key", "local")
	written.Store(true)
	bloodWaitUntil(t, 5*time.Second, func() bool { return bloodWatchInspect(t, fields["endpoint"]).WatchEntries == 2 })
	page, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), MaxKeys: aws.Int32(1)})
	bloodMust(t, err, "list after refresh")
	bloodCheck(t, len(page.Contents) == 1 && aws.ToInt64(page.Contents[0].Size) == 5 && aws.ToString(page.NextContinuationToken) == "key", "refresh displaced local metadata: %+v", page)
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "local", "refresh displaced local bytes")
}
