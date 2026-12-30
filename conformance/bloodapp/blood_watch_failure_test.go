package bloodapp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
)

func TestBloodCacheUpstreamPartialRead(t *testing.T) {
	var complete atomic.Bool
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"same"`)
		if complete.Load() {
			fmt.Fprint(w, "whole")
			return
		}
		// A misconfigured intermediary rewrote 206 to 200.
		w.Header().Set("Content-Range", "bytes 0-1/5")
		fmt.Fprint(w, "wh")
	}))
	t.Cleanup(origin.Close)
	ready, client := bloodLiveServer(t, origin.URL, t.TempDir(), t.TempDir())
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: method, path: "/bucket/key"})
		bloodCheck(t, resp.StatusCode == 502, "%s partial read: %s %q", method, resp.Status, body)
		bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 0, "%s cached a partial read", method)
	}
	complete.Store(true)
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "whole", "lost complete retry")
	bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 1, "complete retry was not cached")
}

func TestBloodWatchInterruptedXML(t *testing.T) {
	for name, broken := range map[string]string{
		"cut":              `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>partial</Key>`,
		"missing-flag":     `<ListBucketResult></ListBucketResult>`,
		"missing-row":      `<ListBucketResult><IsTruncated>false</IsTruncated><KeyCount>1</KeyCount></ListBucketResult>`,
		"broken-record":    `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>bad</Contents></ListBucketResult>`,
		"mixed-content":    `<ListBucketResult><IsTruncated>false</IsTruncated>incomplete</ListBucketResult>`,
		"conflicting-rows": `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>a</Key><Size>1</Size></Contents><Contents><Key>a</Key><Size>2</Size></Contents></ListBucketResult>`,
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>keep</Key><LastModified>2026-01-01T00:00:00Z</LastModified><Size>1</Size></Contents></ListBucketResult>`)
					return
				}
				fmt.Fprint(w, broken)
			}))
			t.Cleanup(origin.Close)
			ready, client := bloodLiveServer(t, origin.URL, t.TempDir(), t.TempDir(), "--upstream-watch", "--upstream-watch-interval=100ms")
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			bloodWaitUntil(t, 5*time.Second, func() bool { return calls.Load() >= 3 })
			view := bloodWatchInspect(t, ready["endpoint"])
			got := bloodListKeys(t, t.Context(), client, "bucket")
			bloodCheck(t, view.WatchScans == 1 && slices.Equal(got, []string{"keep"}), "published interrupted refresh: scans=%d keys=%v", view.WatchScans, got)
		})
	}
}

func watchDeleteOrigin(t *testing.T, keys ...string) (string, *s3.Client) {
	t.Helper()
	endpoint, creds := startDeleteOrigin(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	for _, key := range keys {
		bloodClientPut(t, t.Context(), up, key, "old")
	}
	return endpoint, up
}

func TestBloodWatchBucketInvalidationFailure(t *testing.T) {
	cache := t.TempDir()
	index := filepath.Join(cache, "upstream-index.json")
	data := t.TempDir()
	ctx := t.Context()
	local, proc := openBloodBodies(t, data)
	bloodClientCreateBucket(t, ctx, local, "bucket")
	bloodKillProcess(t, proc)
	const saved = `{"version":1,"scopes":[{"bucket":"bucket","prefix":"","complete":true,"entries":[{"key":"old"}]}]}`
	bloodMust(t, os.WriteFile(index, []byte(saved), 0600), "seed index")
	args := []string{"serve", "--port=0", "--mode=run-through", "--offline", "--data-dir", data, "--cache-dir", cache}
	env := bloodRunThroughEnv("http://127.0.0.1:1")
	// A run without a watcher must still invalidate the persisted view.
	ready, cmd := startTestBlood(t, env, args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodMust(t, os.Rename(index, index+".old"), "retain completed index")
	bloodMust(t, os.Mkdir(index, 0700), "block index replacement")
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodDelete, path: "/bucket"})
	bloodCheck(t, resp.StatusCode == http.StatusInternalServerError, "delete with unwritable index: %s", resp.Status)
	_, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("bucket")})
	bloodMust(t, err, "bucket disappeared before invalidation")
	bloodMust(t, os.Remove(index), "unblock replacement")
	bloodMust(t, os.Rename(index+".old", index), "restore previous index")
	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String("bucket")})
	bloodMust(t, err, "retry delete")
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodKillProcess(t, cmd)
	ready, _ = startTestBlood(t, env, append(args, "--upstream-watch")...)
	client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodCheck(t, len(bloodListKeys(t, ctx, client, "bucket")) == 0, "old scope visible after retry")
}

func TestBloodWatchDeletePublication(t *testing.T) {
	endpoint, up := watchDeleteOrigin(t, "gone", "keep")
	ctx := t.Context()
	cache := t.TempDir()
	index := filepath.Join(cache, "upstream-index.json")
	args := []string{"serve", "--port=0", "--mode=run-through", "--admin-token=admin-secret", "--data-dir", t.TempDir(), "--cache-dir", cache, "--upstream-watch", "--upstream-watch-interval=1h"}
	ready, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--allow-live-writes")...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool { return bloodWatchInspect(t, ready["endpoint"]).WatchEntries == 2 })
	bloodMust(t, os.Rename(index, index+".old"), "retain completed index")
	bloodMust(t, os.Mkdir(index, 0700), "block index replacement")
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodDelete, path: "/bucket/gone"})
	pending, _, _ := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, slices.Equal(bloodListKeys(t, ctx, up, "bucket"), []string{"keep"}), "origin delete failed")
	bloodKillProcess(t, cmd)
	bloodMust(t, os.Remove(index), "unblock replacement")
	bloodMust(t, os.Rename(index+".old", index), "restore previous index")
	ready, _ = startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline")...)
	client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	keys := bloodListKeys(t, ctx, client, "bucket")
	bloodCheck(t, resp.StatusCode == 500 && pending == 1 && slices.Equal(keys, []string{"keep"}), "delete status=%d pending=%d offline=%v", resp.StatusCode, pending, keys)
}

func TestBloodWatchLiveTombstone(t *testing.T) {
	endpoint, up := watchDeleteOrigin(t, "a/gone", "b/1", "b/2", "c", "d/gone")
	target, err := url.Parse(endpoint)
	bloodMust(t, err, "parse origin")
	proxy := httputil.NewSingleHostReverseProxy(target)
	var reads atomic.Int32
	var allowDelete atomic.Bool
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/bucket/a/gone" {
			reads.Add(1)
		}
		if r.Method == http.MethodDelete && !allowDelete.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Force a raw page containing only a tombstone. Its opaque cursor
		// belongs to the provider and must never reach the caller.
		q := r.URL.Query()
		if q.Get("list-type") == "2" && q.Get("prefix") == "" && q.Get("start-after") == "" && q.Get("delimiter") == "" {
			row := func(key string) string {
				return "<Contents><Key>" + key + "</Key><LastModified>2026-01-01T00:00:00Z</LastModified><Size>3</Size></Contents>"
			}
			switch q.Get("continuation-token") {
			case "":
				fmt.Fprint(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>opaque</NextContinuationToken>`, row("a/gone"), `</ListBucketResult>`)
			case "opaque":
				fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated>`, row("b/1"), row("b/2"), row("c"), row("d/gone"), `</ListBucketResult>`)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(origin.Close)
	ready, client := bloodLiveServer(t, origin.URL, t.TempDir(), t.TempDir(), "--upstream-watch", "--upstream-watch-prefix=other/")
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	for _, key := range []string{"a/gone", "d/gone"} {
		resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodDelete, path: "/bucket/" + key})
		bloodCheck(t, resp.StatusCode == 500, "expected deferred delete: %s", resp.Status)
	}
	pending, _, _ := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, pending == 2, "pending=%d", pending)
	checkBloodTombstone(t, ready, "/bucket/a/gone")
	bloodCheck(t, reads.Load() == 0, "tombstone reached origin")
	for delim, expected := range map[string][]string{"": {"b/1", "b/2", "c"}, "/": {"b/", "c"}} {
		t.Run("delimiter="+delim, func(t *testing.T) {
			checkWatchWalk(t, client, &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), MaxKeys: aws.Int32(1), Delimiter: &delim}, expected)
		})
	}
	allowDelete.Store(true)
	bloodWaitUntil(t, 5*time.Second, func() bool {
		left, _, _ := bloodInspectOutbox(t, ready["endpoint"])
		return left == 0
	})
	bloodCheck(t, slices.Equal(bloodListKeys(t, t.Context(), up, "bucket"), []string{"b/1", "b/2", "c"}), "retry left deleted keys upstream")
	checkBloodTombstone(t, ready, "/bucket/a/gone")
	bloodCheck(t, reads.Load() > 0, "acknowledged tombstone still masked origin")
}

func checkBloodTombstone(t *testing.T, ready map[string]string, path string) {
	t.Helper()
	for _, spec := range []bloodS3Request{
		{method: http.MethodGet, path: path},
		{method: http.MethodHead, path: path},
		{method: http.MethodGet, path: path, headers: map[string]string{"Range": "bytes=0-1"}},
	} {
		resp, body := bloodSignedRequest(t, ready, spec)
		bloodCheck(t, resp.StatusCode == http.StatusNotFound, "%+v: %s %q", spec, resp.Status, body)
	}
}

func TestBloodWatchGoTombstoneOffline(t *testing.T) {
	endpoint, _ := watchDeleteOrigin(t, "key")
	data, cache := t.TempDir(), t.TempDir()
	args := []string{"serve", "--port=0", "--mode=run-through", "--admin-token=admin-secret", "--data-dir", data, "--cache-dir", cache}
	ready, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "old", "warm cache")
	checkReadable := func(want bool) {
		t.Helper()
		raw := bloodHTTPGet(t, ready["endpoint"]+"/_stow/inspect?bucket=bucket&prefix=key")
		bloodCheck(t, strings.Count(string(raw), `"readable":`) == 1 && strings.Contains(string(raw), fmt.Sprintf(`"readable":%t`, want)), "cache eligibility: %s", raw)
	}
	checkReadable(true)
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "open shared journal")
	defer out.Close()
	entry := runthrough.OutboxEntry{Operation: runthrough.OutboxDelete, Bucket: "bucket", Key: "key", NextAttempt: time.Now().UTC().Add(time.Hour)}
	deleted, err := out.Enqueue(entry)
	bloodMust(t, err, "publish Go delete")
	checkReadable(false)
	bloodCheck(t, len(bloodListKeys(t, t.Context(), client, "bucket")) == 0, "live LIST missed Go delete")
	checkBloodTombstone(t, ready, "/bucket/key")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	report := offlinePrewarmReport(t, data, cache, "key")
	bloodCheck(t, report.Skipped == 1 && len(report.Results) == 1 && !report.Results[0].Cached && report.Results[0].Reason == "offline", "prewarm missed Go delete: %+v", report)
	ready, _ = startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline")...)
	client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	checkBloodTombstone(t, ready, "/bucket/key")
	bloodMust(t, out.Discard(deleted.ID), "discard Go delete")
	checkReadable(true)
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "old", "discard did not reveal retained cache")
	_, err = out.Enqueue(entry)
	bloodMust(t, err, "restore Go tombstone")
	checkReadable(false)
	checkBloodTombstone(t, ready, "/bucket/key")
	bloodClientPut(t, t.Context(), client, "key", "private")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "private", "tombstone masked local authority")
}

// Restoring is another admission path into the watched catalogue. It must
// enforce the same per-scope limit, even with live watching turned off.
func TestBloodWatchRestoreAdmission(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	cache, data := t.TempDir(), t.TempDir()
	local, proc := openBloodBodies(t, data)
	bloodClientCreateBucket(t, t.Context(), local, "bucket")
	bloodKillProcess(t, proc)
	var doc strings.Builder
	doc.WriteString(`{"version":1,"scopes":[{"bucket":"bucket","prefix":"","complete":true,"entries":[`)
	for i := 0; i < 100000; i++ {
		if i > 0 {
			doc.WriteByte(',')
		}
		fmt.Fprintf(&doc, `{"key":"k%05d"}`, i)
	}
	const end = `]}]}`
	saved := doc.String() + end
	index := filepath.Join(cache, "upstream-index.json")
	bloodMust(t, os.WriteFile(index, []byte(saved), 0600), "seed complete scope")
	args := []string{"serve", "--port=0", "--mode=run-through", "--offline", "--data-dir", data, "--cache-dir", cache, "--admin-token=admin-secret"}
	env := bloodRunThroughEnv("http://127.0.0.1:1")
	ready, cmd := startTestBlood(t, env, append(args, "--upstream-watch")...)
	view := bloodWatchInspect(t, ready["endpoint"])
	bloodCheck(t, view.WatchEntries == 100000 && view.WatchScans == 0, "restored scope: %+v", view)
	bloodKillProcess(t, cmd)

	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		t.Setenv(name, value)
	}
	// One valid 100,000-row parent plus a newer one-row child would
	// exceed the per-scope cap after pruning. Preserve both on refusal.
	overflow := doc.String() + `]},{"bucket":"bucket","prefix":"x/","complete":true,"entries":[{"key":"x/extra"}` + end
	bloodMust(t, os.WriteFile(index, []byte(overflow), 0600), "seed overlapping full scopes")
	bloodRefuseServe(t, binary, "cannot reconcile upstream watch index", append(args, "--upstream-watch")...)
	preserved, err := os.ReadFile(index)
	bloodMust(t, err, "read refused scope projection")
	bloodCheck(t, string(preserved) == overflow, "partial projection changed index")
	invalid := doc.String() + `,{"key":"extra"}` + end
	bloodMust(t, os.WriteFile(index, []byte(invalid), 0600), "add excess row")
	bloodRefuseServe(t, binary, "upstream watch index", args...)
	raw, err := os.ReadFile(index)
	bloodMust(t, err, "preserve invalid index")
	bloodCheck(t, string(raw) == invalid, "refused index changed on disk")

	retained := index + ".retained"
	bloodMust(t, os.Rename(index, retained), "retain excess index")
	bloodMust(t, os.WriteFile(retained, []byte(saved), 0600), "restore complete scope")
	bloodMust(t, os.Symlink(retained, index), "substitute link")
	bloodRefuseServe(t, binary, "upstream watch index", append(args, "--upstream-watch")...)
	bloodMust(t, os.Remove(index), "remove test link")
	bloodMust(t, os.Rename(retained, index), "restore scope")
	ready, _ = startTestBlood(t, env, append(args, "--upstream-watch")...)
	bloodCheck(t, bloodWatchInspect(t, ready["endpoint"]).WatchEntries == 100000, "restore failed after refusal")
}

// Superseded rows in retained snapshots cannot become current just because
// the operator stopped requesting the scope that superseded them.
func TestBloodWatchPrunePreservesNewestRows(t *testing.T) {
	data, cache := t.TempDir(), t.TempDir()
	local, proc := openBloodBodies(t, data)
	bloodClientCreateBucket(t, t.Context(), local, "bucket")
	bloodKillProcess(t, proc)
	var calls atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(origin.Close)
	args := []string{"serve", "--port=0", "--mode=run-through", "--offline", "--upstream-watch", "--data-dir", data, "--cache-dir", cache}
	for _, tc := range []struct {
		name, retained, dropped, want string
	}{
		{"drop-newer-child", "docs/", "docs/sub/", "docs/peer,docs/sub/new"},
		{"drop-newer-parent", "docs/sub/", "docs/", "docs/sub/new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := fmt.Sprintf(`{"version":1,"scopes":[
                {"bucket":"bucket","prefix":%q,"complete":true,"entries":[{"key":"docs/sub/gone"},{"key":"docs/sub/new","etag":"old"}%s]},
                {"bucket":"bucket","prefix":%q,"complete":true,"entries":[{"key":"docs/sub/new","etag":"\"current\""}]},
                {"bucket":"bucket","prefix":"docs/sub/hide/","complete":true,"entries":[]}
            ]}`, tc.retained, map[bool]string{true: `,{"key":"docs/peer"}`}[tc.retained == "docs/"], tc.dropped)
			index := filepath.Join(cache, "upstream-index.json")
			bloodMust(t, os.WriteFile(index, []byte(saved), 0600), "seed overlapping scopes")
			for range 2 {
				ready, cmd := startTestBlood(t, bloodRunThroughEnv(origin.URL), append(args, "--upstream-watch-prefix="+tc.retained)...)
				client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
				input := &s3.ListObjectsV2Input{Bucket: aws.String("bucket"), Prefix: aws.String(tc.retained)}
				page, err := client.ListObjectsV2(t.Context(), input)
				bloodMust(t, err, "list after pruning")
				var keys []string
				for _, obj := range page.Contents {
					keys = append(keys, aws.ToString(obj.Key))
				}
				bloodCheck(t, strings.Join(keys, ",") == tc.want, "pruned rows %v", keys)
				bloodCheck(t, aws.ToString(page.Contents[len(keys)-1].ETag) == `"current"`, "older metadata restored: %+v", page.Contents)
				bloodKillProcess(t, cmd)
				raw, err := os.ReadFile(index)
				bloodMust(t, err, "read pruned index")
				bloodCheck(t, strings.Count(string(raw), `"prefix":`) == 1 && !strings.Contains(string(raw), "gone"), "wrong persisted scopes: %s", raw)
			}
		})
	}
	bloodCheck(t, calls.Load() == 0, "offline upstream calls=%d", calls.Load())
}

// Leave the second scan paginated until a foreground GET fills the watched key.
// The completed omission must retire that fill, including on offline reopen.
func TestBloodWatchRemovalDuringFill(t *testing.T) {
	endpoint, upstream := watchDeleteOrigin(t, "key")
	target, err := url.Parse(endpoint)
	bloodMust(t, err, "origin URL")
	proxy := httputil.NewSingleHostReverseProxy(target)
	listing := make(chan struct{})
	var removed atomic.Bool
	var scans, calls atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("list-type") == "2" {
			w.Header().Set("Content-Type", "application/xml")
			page := scans.Add(1)
			if page == 1 {
				fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>key</Key><Size>3</Size><ETag>"old"</ETag></Contents></ListBucketResult>`)
				return
			}
			if !removed.Load() {
				fmt.Fprintf(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>%d</NextContinuationToken><Contents><Key>a%06d</Key><Size>1</Size></Contents></ListBucketResult>`, page, page)
				if page == 2 {
					close(listing)
				}
				return
			}
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>z</Key><Size>1</Size></Contents></ListBucketResult>`)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/bucket/key" {
			proxy.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unexpected", 400)
	}))
	t.Cleanup(origin.Close)
	data, cache := t.TempDir(), t.TempDir()
	env := bloodRunThroughEnv(origin.URL)
	args := []string{"serve", "--port=0", "--data-dir", data, "--cache-dir", cache, "--mode=run-through", "--upstream-watch", "--upstream-watch-interval=50ms"}
	ready, cmd := startTestBlood(t, env, args...)
	migrationRequest(t, ready, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
	select {
	case <-listing:
	case <-time.After(5 * time.Second):
		t.Fatal("no second scan")
	}
	bloodWaitUntil(t, 5*time.Second, func() bool {
		return strings.Contains(string(bloodHTTPGet(t, ready["endpoint"]+"/_stow/inspect")), `"watch_scanning":true`)
	})
	_, body := migrationRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/key"}, 200)
	v := bloodWatchInspect(t, ready["endpoint"])
	bloodCheck(t, body == "old" && v.WatchScans == 1 && v.WatchEntries == 1 && v.CachedKeyCount == 1, "missing mid-scan fill: %+v", v)
	bloodMust(t, deleteBloodBody(t, upstream, "key"), "confirm origin removal")
	bloodCheck(t, len(bloodListKeys(t, t.Context(), upstream, "bucket")) == 0, "origin retained key")
	removed.Store(true)
	bloodWaitUntil(t, 5*time.Second, func() bool {
		v := bloodWatchInspect(t, ready["endpoint"])
		return v.WatchScans >= 2 && v.WatchDeleted >= 1 && v.CachedKeyCount == 0
	})
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	before := calls.Load()
	ready, cmd = startTestBlood(t, env, append(args, "--offline")...)
	checkBloodTombstone(t, ready, "/bucket/key")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodCheck(t, calls.Load() == before, "offline reopen reached origin")
}
