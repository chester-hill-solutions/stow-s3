package bloodapp

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
)

const bloodDeleteBaseline = `"origin"`

type bloodDeleteOrigin struct {
	mu               sync.Mutex
	etag             string
	loseReply, retry bool
	deletes, heads   int
}

func (o *bloodDeleteOrigin) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if r.URL.Path != "/bucket/key" {
		t.Errorf("unexpected upstream request (bucket must stay local): %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodDelete:
		o.delete(t, w, r)
	case http.MethodHead, http.MethodGet:
		// Early background retries must not observe a lost acknowledgement
		// until the local bucket is gone, regardless of machine speed.
		if r.Method == http.MethodHead && o.deletes > 0 {
			if !o.retry {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			o.heads++
		}
		if o.etag == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", o.etag)
		w.Header().Set("Content-Length", "4")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("body"))
		}
	default:
		t.Errorf("unexpected upstream method %s", r.Method)
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (o *bloodDeleteOrigin) delete(t *testing.T, w http.ResponseWriter, r *http.Request) {
	o.deletes++
	if match := r.Header.Values("If-Match"); len(match) != 1 || match[0] != bloodDeleteBaseline {
		t.Errorf("DELETE #%d If-Match=%q, want original validator", o.deletes, match)
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	if o.deletes == 1 {
		if o.loseReply {
			o.etag = ""
			bloodDropReply(t, w)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !o.retry || o.heads == 0 {
		t.Error("repeated DELETE before reconciling the attempted write")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if o.etag != bloodDeleteBaseline {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	o.etag = ""
	w.WriteHeader(http.StatusNoContent)
}

func bloodPendingBucketDelete(t *testing.T, ready map[string]string) {
	t.Helper()
	pending, entries, prepared := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, pending == 1 && len(entries) == 1 && entries[0]["operation"] == "delete" &&
		entries[0]["terminal"] == false && len(prepared) == 0,
		"want committed pending DELETE: pending=%d entries=%v prepared=%v", pending, entries, prepared)
}

func bloodCheckBucketDeleteJournal(t *testing.T, cache, etag, conflict string) {
	t.Helper()
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "reopen mirror journal")
	defer out.Close()
	entries, err := out.PendingSnapshot()
	bloodMust(t, err, "read committed entries")
	prepared, err := out.PreparedSnapshot()
	bloodMust(t, err, "read prepared entries")
	bloodCheck(t, len(prepared) == 0, "unexpected prepared entries: %+v", prepared)
	if conflict == "" {
		bloodCheck(t, len(entries) == 0, "undrained DELETE: %+v", entries)
	} else {
		bloodCheck(t, len(entries) == 1, "want one terminal conflict: %+v", entries)
		e := entries[0]
		bloodCheck(t, e.Bucket == "bucket" && e.Key == "key" && e.Operation == runthrough.OutboxDelete &&
			e.Attempted && e.Terminal && e.ClaimOwner == "" && e.UpstreamVersion == bloodDeleteBaseline &&
			strings.Contains(e.LastError, conflict), "wrong DELETE conflict: %+v", e)
	}
	state, known, err := out.UpstreamState("bucket", "key")
	bloodMust(t, err, "read durable upstream state")
	bloodCheck(t, known && !state.Unknown && state.Absent == (etag == "") && state.ETag == etag,
		"want durable validator %q, got known=%v state=%+v", etag, known, state)
}

func TestBloodOutboxDeleteAfterBucketRemoval(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		lost, restart, recreateLocal bool
		remote, conflict             string
		deletes                      int
	}{
		{"deferred", false, false, false, "", "", 2},
		{"lost-reply", true, false, false, "", "", 1},
		{"deferred-reopen", false, true, false, "", "", 2},
		{"lost-reply-reopen", true, true, false, "", "", 1},
		{"changed-upstream", false, false, false, `"changed"`, "precondition failed", 2},
		{"newer-local", false, true, true, bloodDeleteBaseline, "local version changed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := &bloodDeleteOrigin{etag: bloodDeleteBaseline, loseReply: tc.lost}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { origin.serve(t, w, r) }))
			t.Cleanup(server.Close)
			data, cache := t.TempDir(), t.TempDir()
			env := append(bloodRunThroughEnv(server.URL), "STOW_POLICY=mirrorWrites")
			args := []string{"serve", "--backend=filesystem", "--port=0", "--mode=run-through",
				"--allow-live-writes", "--admin-token=admin-secret", "--data-dir", data, "--cache-dir", cache}
			ready, proc := startTestBlood(t, env, args...)
			client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "body", "warm origin baseline")

			// A single signed attempt keeps SDK retries from hiding the committed failure.
			resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodDelete, path: "/bucket/key"})
			bloodCheck(t, resp.StatusCode == http.StatusInternalServerError && strings.Contains(body, "verify the outcome before retrying"),
				"committed DELETE: %s %s", resp.Status, body)
			bloodPendingBucketDelete(t, ready)
			resp, body = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodDelete, path: "/bucket"})
			bloodCheck(t, resp.StatusCode == http.StatusNoContent, "local bucket DELETE: %s %s", resp.Status, body)
			bloodPendingBucketDelete(t, ready)

			if tc.restart {
				bloodSignalShutdown(t, proc, syscall.SIGTERM)
				if tc.recreateLocal {
					// An independent local writer must not enqueue another mirror intent.
					bloodGoLocalStoreObject(t, data)
				}
			}
			origin.mu.Lock()
			firstDeletes, firstETag := origin.deletes, origin.etag
			if tc.remote == `"changed"` {
				origin.etag = tc.remote
			}
			origin.retry = true
			origin.mu.Unlock()
			bloodCheck(t, firstDeletes == 1 && (firstETag == "") == tc.lost, "before retry: deletes=%d validator=%q", firstDeletes, firstETag)
			if tc.restart {
				ready, proc = startTestBlood(t, env, args...)
			}
			bloodWaitUntil(t, 8*time.Second, func() bool {
				pending, _, _ := bloodInspectOutbox(t, ready["endpoint"])
				return pending == 0
			})
			bloodSignalShutdown(t, proc, syscall.SIGTERM)
			bloodCheckBucketDeleteJournal(t, cache, tc.remote, tc.conflict)
			origin.mu.Lock()
			heads := origin.heads
			origin.mu.Unlock()
			bloodCheck(t, heads > 0, "missing upstream reconciliation HEAD")

			ready, proc = startTestBlood(t, env, args...)
			if !tc.recreateLocal {
				client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
				bloodClientCreateBucket(t, t.Context(), client, "bucket")
			}
			bloodAdminPost(t, ready["endpoint"]+"/_stow/outbox/retry")
			resp, body = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
			if tc.recreateLocal {
				bloodCheck(t, resp.StatusCode == http.StatusOK && body == "go-local", "new local object: %s %q", resp.Status, body)
			} else {
				bloodCheck(t, resp.StatusCode == http.StatusNotFound, "deleted object resurfaced: %s %q", resp.Status, body)
			}
			bloodSignalShutdown(t, proc, syscall.SIGTERM)
			bloodCheckBucketDeleteJournal(t, cache, tc.remote, tc.conflict)
			origin.mu.Lock()
			defer origin.mu.Unlock()
			bloodCheck(t, origin.deletes == tc.deletes && origin.etag == tc.remote,
				"upstream DELETEs=%d ETag=%q, want %d %q", origin.deletes, origin.etag, tc.deletes, tc.remote)
		})
	}
}
