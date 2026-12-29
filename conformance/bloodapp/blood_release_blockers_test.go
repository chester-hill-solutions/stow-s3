package bloodapp

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestBloodRefusesGuardedMutations(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, backend := range []string{"native", "filesystem", "workspace"} {
		t.Run(backend, func(t *testing.T) {
			var fields map[string]string
			var bucket string
			var reopen func()
			if backend == "filesystem" {
				args := []string{"serve", "--port=0", "--data-dir", t.TempDir()}
				first, proc := startTestBlood(t, nil, args...)
				fields = first
				reopen = func() {
					bloodKillProcess(t, proc)
					fields, _ = startTestBlood(t, nil, args...)
				}
				bucket = "/bucket"
				migrationRequest(t, fields, bloodS3Request{method: "PUT", path: bucket}, 200)
			} else {
				fields, bucket = bloodS3MutationFixture(t, os.Getenv("STOW_BLOOD_APP"), backend)
			}
			key := bucket + "/guarded"
			prior, _ := migrationRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"}, 200)
			_, raw := migrationRequest(t, fields, bloodS3Request{method: "POST", path: key + "?uploads"}, 200)
			var created struct {
				ID string `xml:"UploadId"`
			}
			bloodMust(t, xml.Unmarshal([]byte(raw), &created), "upload ID")
			path := key + "?uploadId=" + url.QueryEscape(created.ID)
			part, _ := migrationRequest(t, fields, bloodS3Request{method: "PUT", path: path + "&partNumber=1", body: "new"}, 200)
			complete := bloodS3Request{method: "POST", path: path, body: "<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>" + part.Header.Get("ETag") + "</ETag></Part></CompleteMultipartUpload>"}
			for _, req := range []bloodS3Request{{method: "DELETE", path: key}, complete} {
				for _, h := range []map[string]string{
					{"If-Match": `"stale"`}, {"If-Match": prior.Header.Get("ETag")}, {"If-None-Match": "*"}, {"If-Match": "*"},
					{"If-Unmodified-Since": "Sun, 06 Nov 1994 08:49:37 GMT"}, {"If-Modified-Since": "Sun, 06 Nov 1994 08:49:37 GMT"},
					{"x-amz-if-match-size": "5"}, {"x-amz-if-match-last-modified-time": "Sun, 06 Nov 1994 08:49:37 GMT"},
				} {
					req.headers = h
					_, body := migrationRequest(t, fields, req, 501)
					bloodCheck(t, strings.Contains(body, "NotImplemented"), "guard %v: %s", h, body)
				}
			}
			// A signed empty value fails authentication before operation admission.
			empty := complete
			empty.headers = map[string]string{"If-Match": ""}
			migrationRequest(t, fields, empty, 403)
			for _, guard := range []string{"<ETag>stale</ETag>", "<Size>1</Size>", "<LastModifiedTime>bad</LastModifiedTime>"} {
				migrationRequest(t, fields, bloodS3Request{method: "POST", path: bucket + "?delete", body: "<Delete><Object><Key>guarded</Key></Object><Object><Key>other</Key>" + guard + "</Object></Delete>"}, 501)
			}
			if reopen != nil {
				reopen()
			}
			_, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: key}, 200)
			bloodCheck(t, body == "prior", "destination changed: %s", body)
			// Race an unconditional writer with a refused completion. The upload
			// must survive, regardless of which request reaches the server first.
			client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
			done := make(chan error, 1)
			go func() {
				_, err := client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: aws.String(bucket[1:]), Key: aws.String("guarded"), Body: strings.NewReader("competing")})
				done <- err
			}()
			stale := complete
			stale.headers = map[string]string{"If-Match": prior.Header.Get("ETag")}
			migrationRequest(t, fields, stale, 501)
			bloodMust(t, <-done, "competing PUT")
			_, body = migrationRequest(t, fields, bloodS3Request{method: "GET", path: key}, 200)
			bloodCheck(t, body == "competing", "competing write lost: %s", body)
			migrationRequest(t, fields, complete, 200)
			_, body = migrationRequest(t, fields, bloodS3Request{method: "GET", path: key}, 200)
			bloodCheck(t, body == "new", "retained part changed: %s", body)
		})
	}
}

func listingFault(fault string, recoverList *atomic.Bool) http.HandlerFunc {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second := r.URL.Query().Get("continuation-token") != ""
		if !recoverList.Load() && (fault == "first" || second && fault == "later") {
			w.WriteHeader(503)
			return
		}
		if !recoverList.Load() && second && fault == "incomplete" {
			fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
			return
		}
		key, more := "a", true
		if second {
			key, more = "b", false
			if !recoverList.Load() {
				if fault == "stalled" {
					more = true
				}
				if fault == "repeated-key" {
					key = "a"
				}
			}
		}
		fmt.Fprintf(w, "<ListBucketResult><Contents><Key>%s</Key><Size>1</Size></Contents><IsTruncated>%t</IsTruncated>", key, more)
		if more {
			fmt.Fprint(w, "<NextContinuationToken>same</NextContinuationToken>")
		}
		fmt.Fprint(w, "</ListBucketResult>")
	})
}

func TestBloodLiveListFailure(t *testing.T) {
	for _, fault := range []string{"first", "later", "incomplete", "stalled", "repeated-key"} {
		t.Run(fault, func(t *testing.T) {
			var recoverList atomic.Bool
			up := httptest.NewServer(listingFault(fault, &recoverList))
			t.Cleanup(up.Close)
			fields, _ := startTestBlood(t, bloodRunThroughEnv(up.URL), "serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
			migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
			migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket/local", body: "keep"}, 200)
			for _, path := range []string{"/bucket", "/bucket?list-type=2"} {
				req := bloodS3Request{method: "GET", path: path}
				recoverList.Store(false)
				_, body := migrationRequest(t, fields, req, 502)
				bloodCheck(t, !strings.Contains(body, "ListBucketResult"), "partial listing: %s", body)
				recoverList.Store(true)
				_, body = migrationRequest(t, fields, req, 200)
				for _, key := range []string{"a", "b", "local"} {
					bloodCheck(t, strings.Count(body, "<Key>"+key+"</Key>") == 1, "wrong listing: %s", body)
				}
			}
		})
	}
}

func mirrorFault(t *testing.T, status int, calls *atomic.Int32, stored *atomic.Pointer[string]) http.HandlerFunc {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.WriteHeader(404)
			return
		}
		if r.Method != "PUT" {
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(500)
			return
		}
		raw, err := io.ReadAll(r.Body)
		value := string(raw)
		if err != nil || value != "committed" || r.Header.Get("If-None-Match") != "*" {
			t.Errorf("unguarded or incorrect mirror: %q, %v", raw, err)
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(status)
			return
		}
		stored.Store(&value)
		w.Header().Set("ETag", `"sent"`)
	})
}

func TestBloodMirrorFailureAcknowledgment(t *testing.T) {
	for _, status := range []int{403, 412, 429, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var calls atomic.Int32
			var stored atomic.Pointer[string]
			up := httptest.NewServer(mirrorFault(t, status, &calls, &stored))
			t.Cleanup(up.Close)
			args := []string{"serve", "--port=0", "--mode=run-through", "--allow-live-writes", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--admin-token=admin-secret"}
			fields, proc := startTestBlood(t, bloodRunThroughEnv(up.URL), args...)
			migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
			migrationRequest(t, fields, bloodS3Request{method: "DELETE", path: "/bucket/key", headers: map[string]string{"If-Match": "*"}}, 501)
			migrationRequest(t, fields, bloodS3Request{method: "POST", path: "/bucket/key?uploadId=absent", headers: map[string]string{"If-None-Match": "*"}}, 501)
			_, before, _ := bloodInspectOutbox(t, fields["endpoint"])
			bloodCheck(t, len(before) == 0 && calls.Load() == 0, "refused request reached mirror: %v", before)
			_, body := migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket/key", body: "committed"}, 500)
			bloodCheck(t, strings.Contains(body, "local mutation completed"), "missing local commit warning: %s", body)
			terminal := status == 403 || status == 412
			_, entries, _ := bloodInspectOutbox(t, fields["endpoint"])
			bloodCheck(t, stored.Load() == nil && len(entries) == 1 && (entries[0]["terminal"] == true) == terminal, "unexpected entries: %v", entries)
			bloodKillProcess(t, proc)
			fields, _ = startTestBlood(t, bloodRunThroughEnv(up.URL), args...)
			_, body = migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/key"}, 200)
			bloodCheck(t, body == "committed", "local write lost: %s", body)
			if terminal {
				bloodAdminPost(t, fields["endpoint"]+"/_stow/outbox/retry")
				_, entries, _ = bloodInspectOutbox(t, fields["endpoint"])
				bloodCheck(t, len(entries) == 1 && entries[0]["terminal"] == true && calls.Load() == 1, "terminal retried: %v", entries)
			} else {
				bloodWaitUntil(t, 5*time.Second, func() bool {
					_, entries, _ := bloodInspectOutbox(t, fields["endpoint"])
					return len(entries) == 0 && calls.Load() == 2 && stored.Load() != nil && *stored.Load() == "committed"
				})
			}
		})
	}
}

// A zero-length Expect PUT needs no interim response. Its final response
// must not drop a following request, even in a separate TLS record.
func TestBloodEmptyExpectPipeline(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, mode := range []string{"plain", "tls"} {
		t.Run(mode, func(t *testing.T) {
			srv := startBloodDownloads(t, os.Getenv("STOW_BLOOD_APP"), mode)
			put, err := url.Parse(bloodTransportPutURL(t, srv.client))
			bloodMust(t, err, "parse target")
			for _, tc := range []struct {
				agent        string
				split, close bool
			}{
				{"pipeline", false, false}, {"pipeline", true, false}, {"aws-cli/2.27.10", true, false}, {"aws-cli/2.27.1 Python/3.13", false, true},
			} {
				func() {
					raw, err := net.DialTimeout("tcp", put.Host, 3*time.Second)
					bloodMust(t, err, "dial")
					defer raw.Close()
					bloodMust(t, raw.SetDeadline(time.Now().Add(6*time.Second)), "deadline")
					var conn net.Conn = raw
					if mode == "tls" {
						conn = tls.Client(raw, srv.tr.TLSClientConfig)
					}
					wire := "PUT " + put.RequestURI() + " HTTP/1.1\r\nHost: " + put.Host + "\r\nUser-Agent: " + tc.agent + "\r\nContent-Length: 0\r\nExpect: 100-continue\r\n\r\n"
					next := "GET /_stow/health HTTP/1.1\r\nHost: " + put.Host + "\r\nConnection: close\r\n\r\n"
					if !tc.split && !tc.close {
						wire += next
					}
					_, err = io.WriteString(conn, wire)
					bloodMust(t, err, "empty PUT")
					if tc.split {
						_, err = io.WriteString(conn, next)
						bloodMust(t, err, "pipelined GET")
					}
					r := bufio.NewReader(conn)
					for i := 0; i < 2; i++ {
						resp, err := http.ReadResponse(r, nil)
						bloodMust(t, err, "read response")
						body, err := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						bloodMust(t, err, "read response body")
						bloodCheck(t, resp.StatusCode == 200, "reply %d: %s %s", i, resp.Status, body)
						if i == 0 {
							bloodCheck(t, resp.Header.Get("ETag") != "" && resp.Close == tc.close, "PUT %q split=%v: close=%v etag=%s", tc.agent, tc.split, resp.Close, resp.Header.Get("ETag"))
							if tc.close {
								break
							}
						} else {
							bloodCheck(t, len(body) > 0, "missing health response")
						}
					}
				}()
			}
		})
	}
}

func TestBloodListWithoutLiveAccess(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/bucket/cached" {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("ETag", `"upstream"`)
		io.WriteString(w, "retained")
	}))
	t.Cleanup(up.Close)
	env := bloodRunThroughEnv(up.URL)
	args := []string{"serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir()}
	fields, proc := startTestBlood(t, env, args...)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket/local", body: "local"}, 200)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/cached"}, 200)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket?list-type=2"}, 502)
	bloodKillProcess(t, proc)
	before := calls.Load()
	for _, flag := range []string{"--offline", "--read-only"} {
		fields, proc = startTestBlood(t, env, append(args, flag)...)
		for _, path := range []string{"/bucket", "/bucket?list-type=2"} {
			_, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: path}, 200)
			bloodCheck(t, strings.Contains(body, "<Key>local</Key>") && strings.Contains(body, "<Key>cached</Key>") == (flag == "--offline"), "%s: %s", flag, body)
		}
		bloodCheck(t, fields["mode"] == "run-through" && calls.Load() == before, "%s contacted the upstream or changed mode", flag)
		bloodKillProcess(t, proc)
	}
}

func TestBloodMirrorDoesNotWeakenDelete(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	bloodClientPut(t, t.Context(), up, "key", "retained")
	ready, client := bloodLiveServer(t, endpoint, t.TempDir(), t.TempDir())
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	_, body := migrationRequest(t, ready, bloodS3Request{method: "DELETE", path: "/bucket/key"}, 500)
	bloodCheck(t, strings.Contains(body, "local mutation completed"), "missing commit warning: %s", body)
	_, entries, _ := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, len(entries) == 1 && entries[0]["operation"] == "delete", "missing guarded delete: %v", entries)
	bloodCheck(t, bloodClientBody(t, t.Context(), up, "bucket", "key") == "retained", "upstream delete lost its condition")
}

func TestBloodCopiedStoreRetainsSaveReceipt(t *testing.T) {
	source, copyDir := t.TempDir(), t.TempDir()
	bloodMCPInitialSaveSession(t, source)
	bloodMust(t, os.WriteFile(filepath.Join(source, "sentinel"), []byte("unrelated"), 0600), "sentinel")
	bloodMust(t, os.CopyFS(copyDir, os.DirFS(source)), "copy stopped store")
	snapshot, err := os.ReadFile(filepath.Join(source, "state.json"))
	bloodMust(t, err, "source snapshot")
	for attempt := 0; attempt < 2; attempt++ {
		s := startBloodMCP(t, copyDir)
		resolved := s.call(t, "stow_object_resolve_save", map[string]any{"key": "report", "request_key": "rk-original"}, false)
		bloodCheck(t, resolved["outcome"] == "committed" && resolved["replayed"] == true, "original receipt lost: %v", resolved)
		obs := s.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
		bloodCheck(t, bloodMCPObjectView(t, obs)["data_base64"] == "b3JpZ2luYWw=", "copied data changed")
		if attempt == 0 {
			s.call(t, "stow_object_save", map[string]any{"key": "report", "data_base64": "bmV3", "request_key": "rk-replace", "replace": true, "observation_token": obs["observation_token"]}, true)
		}
		s.close(t)
	}
	for _, dir := range []string{copyDir, source} {
		data, err := os.ReadFile(filepath.Join(dir, "state.json"))
		bloodMust(t, err, "retained snapshot")
		bloodCheck(t, bytes.Equal(snapshot, data), "refusal changed snapshot")
		sentinel, err := os.ReadFile(filepath.Join(dir, "sentinel"))
		bloodMust(t, err, "retained sentinel")
		bloodCheck(t, string(sentinel) == "unrelated", "changed sentinel")
	}
}

func TestBloodMergedListCursors(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	ctx := t.Context()
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, ctx, up, "bucket")
	for _, key := range []string{"elsewhere", "p/a +", "p/b/child", "p/c"} {
		bloodClientPut(t, ctx, up, key, "remote")
	}
	fields, _ := startTestBlood(t, bloodRunThroughEnv(endpoint), "serve", "--port=0", "--mode=run-through", "--data-dir", t.TempDir())
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodClientPut(t, ctx, client, "p/c", "local")
	bloodClientPut(t, ctx, client, "p/d", "local")
	for _, v2 := range []bool{true, false} {
		marker := ""
		for i, want := range []string{"p/a +", "p/b/", "p/c", "p/d"} {
			q := url.Values{"max-keys": {"1"}, "prefix": {"p/"}, "delimiter": {"/"}}
			if v2 {
				q.Set("list-type", "2")
			}
			if marker != "" {
				if v2 {
					q.Set("continuation-token", marker)
				} else {
					q.Set("marker", marker)
				}
			}
			_, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket?" + q.Encode()}, 200)
			var page struct {
				IsTruncated                                                  bool
				ContinuationToken, NextContinuationToken, Marker, NextMarker string
				Keys                                                         []string `xml:"Contents>Key"`
				Groups                                                       []string `xml:"CommonPrefixes>Prefix"`
			}
			bloodMust(t, xml.Unmarshal([]byte(body), &page), "list page")
			echo, next := page.Marker, page.NextMarker
			if v2 {
				echo, next = page.ContinuationToken, page.NextContinuationToken
			}
			rows := append(page.Keys, page.Groups...)
			bloodCheck(t, len(rows) == 1 && rows[0] == want && echo == marker && page.IsTruncated == (i < 3) && (i == 3 || next == want), "wrong merged page: %s", body)
			marker = next
		}
	}
}
