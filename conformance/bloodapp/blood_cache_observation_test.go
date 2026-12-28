package bloodapp

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
)

func TestBloodCacheFailedFillPreservesObservedValidator(t *testing.T) {
	checkCacheObservation(t, nil, http.StatusInternalServerError, `"A"`)
}

var cacheSelections = []struct {
	name    string
	headers map[string]string
	status  int
	want    string
}{
	{"precondition", map[string]string{"If-Match": `"A"`}, http.StatusPreconditionFailed, `"A"`},
	{"range", map[string]string{"Range": "bytes=4-7"}, http.StatusRequestedRangeNotSatisfiable, `"A"`},
	{"partial", map[string]string{"Range": "bytes=0-0"}, http.StatusPartialContent, `"B"`},
	{"not-modified", map[string]string{"If-None-Match": `"B"`}, http.StatusNotModified, `"B"`},
}

func TestBloodCacheReadSelectionValidator(t *testing.T) {
	for _, tc := range cacheSelections {
		t.Run(tc.name, func(t *testing.T) {
			checkCacheObservation(t, tc.headers, tc.status, tc.want)
		})
	}
}

type cacheOrigin struct {
	value       atomic.Value
	match       atomic.Value
	reads       atomic.Int32
	badChecksum bool
	untagged    string
}

func (o *cacheOrigin) serve(t *testing.T, initial string) string {
	t.Helper()
	o.value.Store(initial)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := o.value.Load().(string)
		etag := `"` + value + `"`
		if value != o.untagged {
			w.Header().Set("ETag", etag)
		}
		if r.Method == http.MethodPut {
			match := r.Header.Get("If-Match")
			o.match.Store(match)
			if match != etag {
				w.WriteHeader(http.StatusPreconditionFailed)
			}
			return
		}
		o.reads.Add(1)
		if o.badChecksum && value == "B" {
			w.Header().Set("X-Amz-Checksum-Crc32", "AAAAAA==")
		}
		w.Header().Set("Content-Length", "1")
		w.Header().Set("X-Amz-Meta-Label", "ordinary")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, value)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func (o *cacheOrigin) checkConflict(t *testing.T, ready map[string]string, want string) {
	t.Helper()
	o.value.Store("C")
	bloodCheckCommittedFailure(t, ready)
	bloodCheck(t, o.match.Load() == want, "PUT used If-Match %v, want %s", o.match.Load(), want)
}

func checkCacheJournal(t *testing.T, cache, want string) {
	t.Helper()
	out, err := runthrough.NewFileOutbox(filepath.Join(cache, "outbox.json"))
	bloodMust(t, err, "reopen journal after read")
	state, known, err := out.UpstreamState("bucket", "key")
	bloodMust(t, err, "read prior validator")
	bloodMust(t, out.Close(), "close journal")
	bloodCheck(t, known == (want != "") && state.ETag == want, "provenance: %+v known=%t, want %q", state, known, want)
}

func checkCacheObservation(t *testing.T, headers map[string]string, status int, want string) {
	t.Helper()
	origin := cacheOrigin{badChecksum: status == http.StatusInternalServerError}
	cache := t.TempDir()
	ready, client := bloodLiveServer(t, origin.serve(t, "A"), t.TempDir(), cache)
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "A", "initial read")
	origin.value.Store("B")
	// Exercise both replacement and revalidation of the retained version.
	for range 2 {
		resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key", headers: headers})
		bloodCheck(t, resp.StatusCode == status, "read: %s %s", resp.Status, body)
		checkCacheJournal(t, cache, want)
	}
	origin.checkConflict(t, ready, want)
}

func TestBloodCacheRefusedFillThenHit(t *testing.T) {
	for _, tc := range cacheSelections {
		if tc.status < 400 {
			continue
		}
		for _, reopen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reopen=%t", tc.name, reopen), func(t *testing.T) {
				var origin cacheOrigin
				cache := t.TempDir()
				args := []string{"serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--data-dir", t.TempDir(), "--cache-dir", cache}
				env := append(bloodRunThroughEnv(origin.serve(t, "B")), "STOW_REVALIDATE=false")
				ready, cmd := startTestBlood(t, env, args...)
				client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
				bloodClientCreateBucket(t, t.Context(), client, "bucket")
				resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key", headers: tc.headers})
				bloodCheck(t, resp.StatusCode == tc.status, "refused: %s %s", resp.Status, body)
				checkCacheJournal(t, cache, "")
				if reopen {
					bloodSignalShutdown(t, cmd, syscall.SIGTERM)
					ready, _ = startTestBlood(t, env, args...)
				}
				resp, body = bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
				bloodCheck(t, resp.StatusCode == 200 && body == "B" && origin.reads.Load() == 1, "hit: %s %s reads=%d", resp.Status, body, origin.reads.Load())
				bloodCheck(t, resp.Header.Get("ETag") == `"B"` && resp.Header.Get("X-Amz-Meta-Label") == "ordinary", "lost origin headers")
				checkCacheJournal(t, cache, `"B"`)
				origin.checkConflict(t, ready, `"B"`)
			})
		}
	}
}

func TestBloodCacheNewValidatorRequiresNewBytes(t *testing.T) {
	origin := cacheOrigin{untagged: "B"}
	cache := t.TempDir()
	ready, client := bloodLiveServer(t, origin.serve(t, "B"), t.TempDir(), cache)
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	resp, _ := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: "/bucket/key", headers: map[string]string{"Range": "bytes=2-3"}})
	bloodCheck(t, resp.StatusCode == http.StatusRequestedRangeNotSatisfiable, "refused: %s", resp.Status)
	checkCacheJournal(t, cache, "")
	origin.value.Store("C")
	got := bloodClientBody(t, t.Context(), client, "bucket", "key")
	checkCacheJournal(t, cache, `"C"`)
	bloodCheck(t, got == "C", "recorded C but returned %q", got)
}
