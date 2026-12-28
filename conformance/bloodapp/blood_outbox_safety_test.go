package bloodapp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
)

func bloodLiveServer(t *testing.T, endpoint, data, cache string, flags ...string) (map[string]string, *s3.Client) {
	t.Helper()
	args := []string{"serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--admin-token=admin-secret", "--data-dir", data, "--cache-dir", cache}
	ready, _ := startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, flags...)...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	return ready, client
}

func TestBloodOutboxRefusesUnjournaledMutation(t *testing.T) {
	for _, failure := range []string{"blocked", "prepared", "exhausted", "token", "missing", "replaced"} {
		t.Run(failure, func(t *testing.T) {
			var writes atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut || r.Method == http.MethodDelete {
					writes.Add(1)
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(provider.Close)
			cache := t.TempDir()
			path := filepath.Join(cache, "outbox.json")
			if failure == "prepared" {
				bloodOutboxPreparedFixture(t, path)
			} else if failure == "token" {
				bloodMust(t, os.WriteFile(path, []byte(`{"version":3,"entries":{},"next_token":18446744073709551615}`), 0600), "seed exhausted token")
			} else if failure == "exhausted" {
				bloodMust(t, os.WriteFile(path, []byte(`{"version":3,"entries":{},"seq":18446744073709551615}`), 0600), "seed exhausted journal")
			} else if failure != "blocked" {
				bloodMust(t, os.WriteFile(path, []byte(`{"version":3,"entries":{}}`), 0600), "seed journal")
			}

			data := t.TempDir()
			ready, client := bloodLiveServer(t, provider.URL, data, cache)
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			switch failure {
			case "blocked":
				bloodMust(t, os.Mkdir(path, 0700), "block journal publication")
			case "missing":
				bloodMust(t, os.Remove(path), "remove open journal")
			case "replaced":
				bloodMust(t, os.WriteFile(path, []byte("damaged"), 0600), "damage open journal")
			}
			resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodPut, path: "/bucket/prepared", body: "uncommitted"})
			bloodCheck(t, resp.StatusCode >= 400, "unprepared PUT succeeded: %s %s", resp.Status, body)
			bloodCheck(t, writes.Load() == 0, "unprepared PUT reached provider")
			state, err := os.ReadFile(filepath.Join(data, "state.json"))
			bloodMust(t, err, "local state")
			bloodCheck(t, !bytes.Contains(state, []byte(`"prepared"`)), "unprepared PUT persisted locally")
		})
	}
}

func TestBloodOutboxRefusesCorruptJournal(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	t.Setenv("STOW_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("STOW_ACCESS_KEY_ID", "AK")
	t.Setenv("STOW_SECRET_ACCESS_KEY", "SK")
	for label, raw := range map[string]string{
		"empty": "", "null": "null", "truncated": "STOWOUT4", "malformed": `{"entries":`,
		"unknown-schema": `{"version":4,"entries":{}}`,
		"mismatched-id":  `{"entries":{"one":{"id":"two","operation":"put","bucket":"bucket","key":"key"}}}`,
		"overlap":        `{"entries":{"one":{"id":"one","operation":"put","bucket":"bucket","key":"key"}},"prepared":{"one":{"id":"one","operation":"put","bucket":"bucket","key":"key"}}}`,
		"unknown-field":  "STOWOUT4\x04\x00\x00\x00\x08\x04\x38\x01",
		"bad-length":     "STOWOUT4\x04\x00\x00\x00\x08\x04",
	} {
		t.Run(label, func(t *testing.T) {
			cache := t.TempDir()
			path := filepath.Join(cache, "outbox.json")
			bloodMust(t, os.WriteFile(path, []byte(raw), 0600), "plant bad journal")
			bloodRefuseServe(t, binary, "outbox", "serve", "--port=0", "--mode=run-through", "--offline", "--data-dir", t.TempDir(), "--cache-dir", cache)
			after, err := os.ReadFile(path)
			bloodMust(t, err, "journal preserved")
			bloodCheck(t, string(after) == raw, "bad journal overwritten")
		})
	}
}

func TestBloodOutboxRecordsReadBaselineAcrossRestart(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "baseline")
	data, cache := t.TempDir(), t.TempDir()
	ready, proc := startTestBlood(t, bloodRunThroughEnv(endpoint), "serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--data-dir", data, "--cache-dir", cache)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "baseline", "first read")
	bloodSignalShutdown(t, proc, syscall.SIGTERM)
	bloodClientPut(t, ctx, up, "key", "other writer")
	ready, client = bloodLiveServer(t, endpoint, data, cache)
	bloodCheckCommittedFailure(t, ready)
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "local", "local commit lost")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "other writer", "newer upstream write overwritten")
	_, pending, _ := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, len(pending) == 1 && pending[0]["terminal"] == true, "missing terminal conflict: %+v", pending)
}

func TestBloodOutboxPropagatesPublishedObjects(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bucket := aws.String("bucket")
	bloodClientCreateBucket(t, ctx, up, *bucket)
	ready, client := bloodLiveServer(t, endpoint, t.TempDir(), t.TempDir())
	bloodClientCreateBucket(t, ctx, client, *bucket)
	bloodClientPut(t, ctx, client, "seed", "hello")
	t.Run("copy", func(t *testing.T) {
		_, err := client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: bucket, Key: aws.String("copied"), CopySource: aws.String("bucket/seed")})
		bloodMust(t, err, "copy")
		bloodCheck(t, bloodClientBody(t, ctx, up, *bucket, "copied") == "hello", "copy body")
	})
	t.Run("multipart", func(t *testing.T) {
		key := aws.String("assembled")
		created, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: bucket, Key: key, Metadata: map[string]string{"note": "preserved"}})
		bloodMust(t, err, "create multipart")
		part, err := client.UploadPart(ctx, &s3.UploadPartInput{Bucket: bucket, Key: key, UploadId: created.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader("assembled bytes")})
		bloodMust(t, err, "stage part")
		_, err = up.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: key})
		bloodCheck(t, err != nil, "staged part propagated")
		_, err = client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: bucket, Key: key, UploadId: created.UploadId, MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{ETag: part.ETag, PartNumber: aws.Int32(1)}}}})
		bloodMust(t, err, "complete")
		bloodCheck(t, bloodClientBody(t, ctx, up, *bucket, *key) == "assembled bytes", "completed body")
		meta, err := up.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: key})
		bloodMust(t, err, "completed metadata")
		bloodCheck(t, meta.Metadata["note"] == "preserved", "completed metadata: %+v", meta.Metadata)
	})
	t.Run("batch-delete", func(t *testing.T) {
		bloodClientPut(t, ctx, client, "second", "second")
		for _, key := range []string{"seed", "second"} {
			bloodCheck(t, bloodClientBody(t, ctx, up, *bucket, key) != "", "missing before delete: %s", key)
		}
		_, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: bucket, Delete: &types.Delete{Quiet: aws.Bool(true), Objects: []types.ObjectIdentifier{{Key: aws.String("seed")}, {Key: aws.String("second")}, {Key: aws.String("seed")}}},
		})
		bloodMust(t, err, "batch delete")
		for _, key := range []string{"seed", "second"} {
			_, err = up.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: &key})
			bloodCheck(t, err != nil, "survived upstream: %s", key)
		}
	})
	bloodInspectOutboxDrained(t, ready["endpoint"])
}

func TestBloodOutboxRetryVerifiesVersionAndValidators(t *testing.T) {
	for _, test := range []struct {
		name, version string
		puts          int32
	}{
		{"stale-local-version", "older", 0},
		{"different-etag-same-size", "", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var puts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "8")
				w.Header().Set("ETag", `"different"`)
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("x-amz-meta-origin", "go")
				if r.Method == http.MethodPut {
					puts.Add(1)
					w.Header().Del("Content-Length")
					w.WriteHeader(http.StatusPreconditionFailed)
				}
			}))
			t.Cleanup(provider.Close)
			data, cache := t.TempDir(), t.TempDir()
			bloodGoLocalStoreObject(t, data)
			out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
			bloodMust(t, err, "open")
			_, err = out.Enqueue(runthrough.OutboxEntry{Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "key", UpstreamAbsent: true, Version: test.version, Attempted: true, Attempts: 1, CreatedAt: time.Now().UTC()})
			bloodMust(t, err, "enqueue")
			bloodMust(t, out.Close(), "close")
			ready, _ := bloodLiveServer(t, provider.URL, data, cache)
			// Exercise the startup retry. A manual retry racing it would
			// return 500 if it wins and 200 if startup already handled it.
			bloodWaitUntil(t, 4*time.Second, func() bool {
				_, entries, _ := bloodInspectOutbox(t, ready["endpoint"])
				return len(entries) == 1 && entries[0]["terminal"] == true
			})
			_, entries, _ := bloodInspectOutbox(t, ready["endpoint"])
			bloodCheck(t, len(entries) == 1 && entries[0]["terminal"] == true && puts.Load() == test.puts, "wrong recovery: entries=%v puts=%d", entries, puts.Load())
		})
	}
}

// Send one signed attempt: an SDK retry could apply another local mutation and
// hide the first response. Go's mapStorageError reports ErrMutationCommitted.
func bloodCheckCommittedFailure(t *testing.T, ready map[string]string) {
	t.Helper()
	resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodPut, path: "/bucket/key", body: "local"})
	bloodCheck(t, resp.StatusCode == http.StatusInternalServerError && strings.Contains(body, "<Code>InternalError</Code>") &&
		strings.Contains(body, "verify the outcome before retrying"), "committed response: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == http.StatusOK && body == "local", "committed bytes: %s %q", resp.Status, body)
}

func TestBloodOutboxRefreshesLiveGoJournal(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	data, cache := t.TempDir(), t.TempDir()
	bloodGoLocalStoreObject(t, data)
	ready, client := bloodLiveServer(t, endpoint, data, cache)
	// This change arrives after Blood has opened the initially empty journal.
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "open outbox")
	defer out.Close()
	_, err = out.Enqueue(runthrough.OutboxEntry{Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "key", UpstreamAbsent: true, CreatedAt: time.Now().UTC()})
	bloodMust(t, err, "enqueue externally")
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "go-local", "external retry missing")
	bloodClientPut(t, ctx, client, "another", "blood")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "another") == "blood", "Blood failed after external update")
	for _, key := range []string{"key", "another"} {
		state, known, err := out.UpstreamState("bucket", key)
		bloodMust(t, err, "reload provenance")
		bloodCheck(t, known && state.ETag != "" && !state.Absent, "lost provenance: %s %+v", key, state)
	}
}

func TestBloodOutboxReadRequiresDurableProvenance(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	bloodClientPut(t, t.Context(), up, "key", "original")
	cache := t.TempDir()
	ready, client := bloodLiveServer(t, endpoint, t.TempDir(), cache)
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	path := filepath.Join(cache, "outbox.json")
	bloodMust(t, os.Mkdir(path, 0700), "block journal")
	resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == http.StatusInternalServerError && strings.Contains(body, "InternalError"), "read without durable provenance: %s %s", resp.Status, body)
	bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 0, "blocked read cached")
	bloodMust(t, os.Remove(path), "unblock journal")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "original", "read after recovery")
}

func TestBloodOutboxRejectsFailedLocalCommit(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			data, cache := t.TempDir(), t.TempDir()
			bloodGoLocalStoreObject(t, data)
			ready, client := bloodLiveServer(t, endpoint, data, cache)
			restore := bloodBlockSnapshot(t, data)
			req := bloodS3Request{method: method, path: "/bucket/key"}
			if method == http.MethodPut {
				req.body = "new-data"
			}
			resp, body := bloodSignedRequest(t, ready, req)
			bloodCheck(t, resp.StatusCode == http.StatusInternalServerError, "failed commit: %s %s", resp.Status, body)
			restore()
			bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
			_, entries, prepared := bloodInspectOutbox(t, ready["endpoint"])
			bloodCheck(t, len(entries)+len(prepared) == 0, "uncommitted intent survived: %v %v", entries, prepared)
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "go-local", "failed commit changed the local value")
			bloodClientPut(t, ctx, client, "another", "success")
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "go-local", "later publication included failed write")
			_, err := up.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
			bloodCheck(t, err != nil, "uncommitted value propagated")
		})
	}
}

func TestBloodOutboxWatchPrefetchProvenance(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "watched")
	cache := t.TempDir()
	ready, client := bloodLiveServer(t, endpoint, t.TempDir(), cache, "--upstream-watch", "--upstream-watch-interval=50ms", "--upstream-watch-prefetch", "--upstream-watch-trust=5s")
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodWaitUntil(t, 5*time.Second, func() bool {
		return bloodWatchInspect(t, ready["endpoint"]).WatchPrefetch == 1
	})
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "read prefetch journal")
	defer out.Close()
	state, known, err := out.UpstreamState("bucket", "key")
	bloodMust(t, err, "prefetch provenance")
	bloodCheck(t, known && state.ETag != "" && !state.Absent, "missing prefetch provenance: %+v", state)
}

func TestBloodOutboxRecoversInterruptedLocalPublication(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	data, cache := t.TempDir(), t.TempDir()
	bloodGoLocalStoreObject(t, data)
	args := []string{"serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--admin-token=admin-secret", "--data-dir", data, "--cache-dir", cache}
	ready, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), args...)
	// Deny installation after the metadata decision. Substituting a
	// directory at the old path is now caught before commit.
	restore := denyBloodBodyWrites(t, data)
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodPut, path: "/bucket/key", body: "new-data"})
	bloodCheck(t, resp.StatusCode == 500, "interrupted publication: %s", resp.Status)
	_, entries, prepared := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, len(entries) == 0 && len(prepared) == 1, "lost prepared intent: %+v %+v", entries, prepared)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	restore()
	staged, err := filepath.Glob(filepath.Join(data, ".stow-stages", "*.next-*"))
	bloodMust(t, err, "locate staged body")
	bloodCheck(t, len(staged) == 1, "missing stage: %v", staged)
	info, err := os.Stat(staged[0])
	bloodMust(t, err, "inspect stage")
	bloodMust(t, os.WriteFile(staged[0], []byte("tampered"), 0600), "damage staged bytes")
	bloodRefuseServe(t, binary, "recovery", "serve", "--port=0", "--data-dir", data)
	bloodMust(t, os.WriteFile(staged[0], []byte("new-data"), 0600), "repair stage")
	bloodMust(t, os.Chtimes(staged[0], info.ModTime(), info.ModTime()), "restore publication stamp")
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "open interrupted outbox")
	intents, err := out.PreparedSnapshot()
	bloodMust(t, err, "load prepared")
	bloodCheck(t, len(intents) == 1, "wrong prepared count %d", len(intents))
	e := intents[0]
	bloodMust(t, out.RenewPrepared(e.ID, e.PreparedOwner, e.PreparedToken, time.Hour), "retain interrupted lease")
	ready, offline := startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline")...)
	resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodPut, path: "/bucket/key", body: "private"})
	bloodCheck(t, resp.StatusCode == http.StatusConflict && strings.Contains(body, "OperationAborted"), "offline overwrite: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == 200 && body == "new-data", "offline recovery: %s %q", resp.Status, body)
	bloodSignalShutdown(t, offline, syscall.SIGTERM)
	bloodMust(t, out.RenewPrepared(e.ID, e.PreparedOwner, e.PreparedToken, time.Nanosecond), "expire lease")
	bloodMust(t, out.Close(), "close journal")
	ready, _ = startTestBlood(t, bloodRunThroughEnv(endpoint), args...)
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "new-data", "wrong recovered bytes propagated")
	bloodInspectOutboxDrained(t, ready["endpoint"])
}

func TestBloodOutboxRespectsLiveGoClaim(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	data, cache := t.TempDir(), t.TempDir()
	bloodGoLocalStoreObject(t, data)
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "open claims")
	defer out.Close()
	e, err := out.Enqueue(runthrough.OutboxEntry{Bucket: "bucket", Key: "key", Operation: runthrough.OutboxPut, UpstreamAbsent: true})
	bloodMust(t, err, "enqueue")
	owner := "stow-" + strconv.Itoa(os.Getpid()) + "-active"
	claim, ok, err := out.Claim(e.ID, owner, time.Nanosecond)
	bloodMust(t, err, "claim")
	bloodCheck(t, ok, "claim refused")
	ready, _ := bloodLiveServer(t, endpoint, data, cache)
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	_, entries, _ := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, len(entries) == 1 && entries[0]["claim_owner"] == owner, "live claim displaced: %+v", entries)
	bloodMust(t, out.Release(e.ID, owner, claim.Entry.ClaimToken), "release live claim")
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "go-local", "released claim missed")
}

func TestBloodOutboxRetryAfterLostAcknowledgement(t *testing.T) {
	// Lose access to the journal after the upstream accepted a PUT but before
	// Stow can clear its claim. The same server must reconcile that claim.
	ctx := t.Context()
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	cache := t.TempDir()
	path := filepath.Join(cache, "outbox.json")
	target, err := url.Parse(endpoint)
	bloodMust(t, err, "parse upstream")
	proxy := httputil.NewSingleHostReverseProxy(target)
	var puts atomic.Int32
	proxy.ModifyResponse = func(r *http.Response) error {
		if r.Request.Method == http.MethodPut && puts.Add(1) == 1 {
			return os.Rename(path, path+".saved")
		}
		return nil
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	ready, client := bloodLiveServer(t, server.URL, t.TempDir(), cache)
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodCheckCommittedFailure(t, ready)
	bloodMust(t, os.Rename(path+".saved", path), "restore journal after upstream reply")
	bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
	bloodInspectOutboxDrained(t, ready["endpoint"])
	bloodCheck(t, puts.Load() == 1, "sent %d PUTs after losing the acknowledgement", puts.Load())
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "local", "wrong remote data")
}

func TestBloodCacheRetainsRefusedWrites(t *testing.T) {
	ctx := t.Context()
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "cached")
	data, cache := t.TempDir(), t.TempDir()
	args := []string{"serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--admin-token=admin-secret", "--data-dir", data, "--cache-dir", cache}
	ready, proc := startTestBlood(t, bloodRunThroughEnv(endpoint), args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", "key") == "cached", "failed cache warmup")
	for _, spec := range []bloodS3Request{
		{method: "PUT", path: "/bucket/key", headers: map[string]string{"If-Match": `"unknown"`}, body: "new"},
		{method: "PUT", path: "/bucket/key", headers: map[string]string{"X-Amz-Copy-Source": "/bucket/missing"}},
		{method: "POST", path: "/bucket/key?uploadId=missing", body: "<CompleteMultipartUpload/>"},
	} {
		resp, body := bloodSignedRequest(t, ready, spec)
		bloodCheck(t, resp.StatusCode >= 400 && resp.StatusCode < 500, "expected refusal: %s %s", resp.Status, body)
		bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 1, "%v evicted cached key", spec)
	}
	restore := bloodBlockSnapshot(t, data)
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: "PUT", path: "/bucket/key", body: "new"})
	restore()
	bloodCheck(t, resp.StatusCode == 500, "failed local commit: %s", resp.Status)
	bloodInspectOutboxDrained(t, ready["endpoint"])
	bloodSignalShutdown(t, proc, syscall.SIGTERM)
	ready, _ = startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline")...)
	resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == 200 && body == "cached", "offline cache lost on failed write: %s %q", resp.Status, body)
}

func TestBloodMirrorWritesKeepsBucketCreationLocal(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	target, err := url.Parse(upstreamURL)
	bloodMust(t, err, "parse upstream endpoint")
	backend := httputil.NewSingleHostReverseProxy(target)
	var createCalls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			createCalls.Add(1)
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	env := append(bloodRunThroughEnv(proxy.URL), "STOW_POLICY=mirrorWrites")
	fields, _ := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--allow-live-writes", "--admin-token", "admin-secret")
	status := bloodHTTPGet(t, fields["endpoint"]+"/_stow/status")
	bloodCheck(t, bytes.Contains(status, []byte(`"write_policy":"mirrorWrites"`)), "write policy: %s", status)
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "made-here")
	_, err = client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("made-here")})
	bloodMust(t, err, "head local bucket")
	bloodCheck(t, createCalls.Load() == 0, "upstream CreateBucket calls=%d", createCalls.Load())
	pending, entries, prepared := bloodInspectOutbox(t, fields["endpoint"])
	bloodCheck(t, pending == 0 && len(entries) == 0 && len(prepared) == 0,
		"bucket creation queued an upstream mutation: pending=%d entries=%v prepared=%v", pending, entries, prepared)

	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	buckets, err := up.ListBuckets(ctx, &s3.ListBucketsInput{})
	bloodMust(t, err, "list upstream buckets")
	for _, bucket := range buckets.Buckets {
		if aws.ToString(bucket.Name) == "made-here" {
			t.Fatal("local bucket creation appeared in upstream inventory")
		}
	}
}
