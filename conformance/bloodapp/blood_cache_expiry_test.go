package bloodapp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestBloodCacheExpiryDuringFailedRevalidation(t *testing.T) {
	const ttl = time.Second
	var gets, heads atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if gets.Add(1) == 1 {
				w.Header().Set("ETag", `"original"`)
				_, _ = io.WriteString(w, "retained")
				return
			}
		case http.MethodHead:
			if heads.Add(1) == 2 {
				// Revalidation has started while the entry is readable. Holding
				// this HEAD for its entire lifetime guarantees expiry on return.
				select {
				case <-time.After(ttl):
				case <-r.Context().Done():
					return
				}
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(origin.Close)
	ready, client := bloodLiveServer(t, origin.URL, t.TempDir(), t.TempDir(), "--cache-ttl="+ttl.String())
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	req := bloodS3Request{method: http.MethodGet, path: "/bucket/key"}
	for _, step := range []string{"warm", "unexpired fallback"} {
		resp, body := bloodSignedRequest(t, ready, req)
		bloodCheck(t, resp.StatusCode == 200 && body == "retained", "%s: %s %q", step, resp.Status, body)
	}
	bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 1, "missing warm entry")
	resp, body := bloodSignedRequest(t, ready, req)
	bloodCheck(t, heads.Load() == 2 && gets.Load() == 1, "HEAD=%d GET=%d", heads.Load(), gets.Load())
	bloodCheck(t, resp.StatusCode == 502 && strings.Contains(body, "BadGateway"), "expired fallback: %s %q", resp.Status, body)
	bloodCheck(t, bloodInspectCachedCount(t, ready["endpoint"]) == 0, "expired entry retained")
}

func TestBloodCacheUnprovedBody(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	for _, key := range []string{"missing", "short", "long", "foreign", "healthy"} {
		bloodClientPut(t, t.Context(), up, key, "retained")
	}
	data, cache := t.TempDir(), t.TempDir()
	args := []string{"serve", "--port=0", "--data-dir", data, "--cache-dir", cache, "--mode=run-through"}
	ready, cmd := startTestBlood(t, bloodRunThroughEnv(endpoint), args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	for _, key := range []string{"missing", "short", "long", "foreign", "healthy"} {
		bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", key) == "retained", "warm %s", key)
	}
	state := filepath.Join(cache, "state.json")
	snapshot, err := os.ReadFile(state)
	bloodMust(t, err, "read committed cache")
	bloodMust(t, os.Remove(bloodBodyFile(cache, "missing")), "remove body")
	foreign := bloodBodyFile(cache, "foreign")
	bloodMust(t, os.Rename(foreign, foreign+".original"), "retain original inode")
	contents := map[string]string{"short": "ret", "long": "retained!", "foreign": "retained"}
	info := make(map[string]os.FileInfo)
	for key, body := range contents {
		path := bloodBodyFile(cache, key)
		bloodMust(t, os.WriteFile(path, []byte(body), 0600), "substitute "+key)
		info[key], err = os.Lstat(path)
		bloodMust(t, err, "stat "+key)
	}
	for _, mode := range []string{"online", "offline"} {
		if mode == "offline" {
			bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			t.Run("offline-report", func(t *testing.T) {
				assertPrewarmProbes(t, data, cache)
			})
			ready, cmd = startTestBlood(t, bloodRunThroughEnv(endpoint), append(args, "--offline")...)
		}
		t.Run(mode+"-inspect", func(t *testing.T) {
			assertCacheProbes(t, ready["endpoint"])
		})
		for _, key := range []string{"missing", "short", "long", "foreign"} {
			assertCacheRefusal(t, ready, key)
		}
		resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/healthy"})
		bloodCheck(t, resp.StatusCode == 200 && body == "retained", "%s: unrelated body lost", mode)
		current, err := os.ReadFile(state)
		bloodMust(t, err, "read preserved cache")
		bloodCheck(t, string(current) == string(snapshot), "%s: changed ownership evidence", mode)
		_, err = os.Lstat(bloodBodyFile(cache, "missing"))
		bloodCheck(t, os.IsNotExist(err), "%s: missing file recreated", mode)
		for key, want := range contents {
			path := bloodBodyFile(cache, key)
			after, err := os.Lstat(path)
			bloodMust(t, err, "restat "+key)
			got, err := os.ReadFile(path)
			bloodMust(t, err, "read "+key)
			bloodCheck(t, os.SameFile(info[key], after) && string(got) == want, "%s: replaced %s", mode, key)
		}
	}
}

func assertCacheProbes(t *testing.T, endpoint string) {
	t.Helper()
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"", 5}, {"?bucket=bucket&prefix=he&limit=1", 1}, {"?bucket=bucket&prefix=fo&limit=1", 1}, {"?limit=0", 0}, {"?bucket=other", 0},
	} {
		raw := bloodHTTPGet(t, endpoint+"/_stow/inspect"+tc.query)
		var v struct {
			Count   int `json:"cached_key_count"`
			Entries []struct {
				Key      string
				Readable *bool
			} `json:"cached_keys"`
		}
		bloodMust(t, json.Unmarshal(raw, &v), "inspect cache proof")
		bloodCheck(t, v.Count == 5 && len(v.Entries) == tc.want, "inspect %s: %s", tc.query, raw)
		for _, row := range v.Entries {
			if row.Readable == nil || *row.Readable != (row.Key == "healthy") {
				t.Errorf("inspect %s misreported %s", tc.query, row.Key)
			}
		}
	}
}

type bloodPrewarmReport struct {
	Warmed, Failed, Skipped int
	Results                 []struct {
		Key, Reason string
		Cached      bool
		Bytes       int
	}
}

func offlinePrewarmReport(t *testing.T, data, cache, keys string) bloodPrewarmReport {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Getenv("STOW_BLOOD_APP"), "prewarm", "--offline", "--bucket=bucket", "--data-dir", data, "--cache-dir", cache, "--keys="+keys)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	bloodMust(t, err, "offline prewarm")
	var v bloodPrewarmReport
	bloodDecodeJSONLine(t, string(out), &v)
	return v
}

func assertPrewarmProbes(t *testing.T, data, cache string) {
	t.Helper()
	v := offlinePrewarmReport(t, data, cache, "missing,short,long,foreign,healthy,absent")
	bloodCheck(t, v.Warmed == 1 && v.Failed == 0 && v.Skipped == 5 && len(v.Results) == 6, "prewarm counts: %+v", v)
	for _, row := range v.Results {
		switch row.Key {
		case "healthy":
			bloodCheck(t, row.Cached && row.Bytes == 8 && row.Reason == "", "healthy report: %+v", row)
		case "absent":
			bloodCheck(t, !row.Cached && row.Reason == "offline", "absent report: %+v", row)
		default:
			bloodCheck(t, !row.Cached && strings.Contains(row.Reason, "cannot verify cached object"), "unproved report: %+v", row)
		}
	}
}

func TestBloodCacheOnlyListDoesNotInventOriginTime(t *testing.T) {
	var calls atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, "data")
	}))
	t.Cleanup(src.Close)
	args := []string{"serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir()}
	env := bloodRunThroughEnv(src.URL)
	ready, cmd := startTestBlood(t, env, args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	bloodClientPut(t, t.Context(), client, "local", "local")
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "cached") == "data", "warm")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	before := calls.Load()
	ready, _ = startTestBlood(t, env, append(args, "--offline")...)
	for _, path := range []string{"/bucket", "/bucket?list-type=2"} {
		response, xml := bloodSignedRequest(t, ready, bloodS3Request{method: http.MethodGet, path: path})
		if response.StatusCode != 200 || !strings.Contains(xml, "<Key>cached</Key><ETag>") || !strings.Contains(xml, "<Key>local</Key><LastModified>") || strings.Count(xml, "<LastModified>") != 1 {
			t.Errorf("listing %s: %s", response.Status, xml)
		}
	}
	bloodCheck(t, calls.Load() == before, "offline origin traffic")
}

func assertCacheRefusal(t *testing.T, ready map[string]string, key string) {
	t.Helper()
	head, data := bloodSignedRequest(t, ready, bloodS3Request{method: "HEAD", path: "/bucket/" + key})
	bloodCheck(t, head.StatusCode == 500 && data == "", "%s HEAD: %s %q", key, head.Status, data)
	for _, headers := range []map[string]string{nil, {"Range": "bytes=1-2"}, {"If-None-Match": "*"}, nil} {
		resp, body := bloodSignedRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/" + key, headers: headers})
		bloodCheck(t, resp.StatusCode == 500 && strings.Contains(body, "InternalError") && !strings.Contains(body, "retained"),
			"%s %v: %s %q", key, headers, resp.Status, body)
	}
}

func TestBloodInspectOutboxRefreshFailure(t *testing.T) {
	cache := t.TempDir()
	path := filepath.Join(cache, "outbox.json")
	const valid = `{"version":3,"entries":{"one":{"id":"one","operation":"delete","bucket":"bucket","key":"gone"}}}`
	bloodMust(t, os.WriteFile(path, []byte(valid), 0600), "seed journal")
	ready, _ := startTestBlood(t, bloodRunThroughEnv("http://127.0.0.1:1"), "serve", "--port=0", "--offline", "--mode=run-through", "--data-dir", t.TempDir(), "--cache-dir", cache)
	for _, raw := range []string{valid, "broken", valid} {
		bloodMust(t, os.WriteFile(path, []byte(raw), 0600), "update journal")
		var page struct {
			LastError string                `json:"last_upstream_error"`
			Pending   int                   `json:"outbox_pending"`
			Entries   []struct{ ID string } `json:"outbox_entries"`
		}
		body := bloodHTTPGet(t, ready["endpoint"]+"/_stow/inspect?limit=0")
		bloodMust(t, json.Unmarshal(body, &page), "decode outbox status")
		bloodCheck(t, page.Pending == 1 && len(page.Entries) == 1 && page.Entries[0].ID == "one", "last known outbox: %s", body)
		want := ""
		if raw == "broken" {
			want = "outbox refresh failed; showing last known entries"
		}
		bloodCheck(t, page.LastError == want, "refresh diagnostic: %q, want %q", page.LastError, want)
		after, err := os.ReadFile(path)
		bloodMust(t, err, "read journal after inspect")
		bloodCheck(t, string(after) == raw, "inspection rewrote journal")
	}
}
