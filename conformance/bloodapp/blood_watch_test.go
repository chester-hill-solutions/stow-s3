package bloodapp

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

type bloodWatchView struct {
	CachedKeyCount int  `json:"cached_key_count"`
	WatchEnabled   bool `json:"watch_enabled"`
	WatchScans     int  `json:"watch_scans"`
	WatchEntries   int  `json:"watch_entries"`
	WatchChanged   int  `json:"watch_changed"`
	WatchDeleted   int  `json:"watch_deleted"`
	WatchPrefetch  int  `json:"watch_prefetch_ok"`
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
