package bloodapp

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type bloodDownloadServer struct {
	client           *s3.Client
	endpoint, bucket string
	tr               *http.Transport
	seed             func(string, string)
}

func startBloodDownloads(t *testing.T, binary, mode string, args ...string) bloodDownloadServer {
	t.Helper()
	return startBloodDownloadsFrom(t, binary, mode, nil, args...)
}

func startBloodDownloadsFrom(t *testing.T, binary, mode string, env []string, args ...string) bloodDownloadServer {
	t.Helper()
	srv := bloodDownloadServer{tr: &http.Transport{}}
	t.Cleanup(srv.tr.CloseIdleConnections)
	if mode == "workspace" {
		fixture := prepareBloodWorkspaceServe(t, binary)
		ready, _ := startBloodWorkspaceServe(t, binary, fixture, args...)
		srv.endpoint, srv.client = bloodWorkspaceClientFromReady(t, ready)
		srv.bucket = fixture.bucket
		srv.seed = func(key, body string) {
			bloodMust(t, os.WriteFile(filepath.Join(fixture.root, key), []byte(body), 0o600), "seed "+key)
		}
	} else {
		fields, _ := bloodStartTransport(t, mode, srv.tr, env, args...)
		srv.endpoint, srv.bucket = fields["endpoint"], "bucket"
		srv.client = bloodTransportClient(fields, srv.tr)
		bloodClientCreateBucket(t, t.Context(), srv.client, srv.bucket)
		srv.seed = func(key, body string) { bloodClientPut(t, t.Context(), srv.client, key, body) }
	}
	return srv
}

func (srv bloodDownloadServer) get(t *testing.T, key string) *http.Response {
	t.Helper()
	return srv.signedRead(t, &s3.GetObjectInput{Bucket: aws.String(srv.bucket), Key: aws.String(key)})
}

func (srv bloodDownloadServer) signedRead(t *testing.T, input *s3.GetObjectInput) *http.Response {
	t.Helper()
	get, err := s3.NewPresignClient(srv.client).PresignGetObject(t.Context(), input)
	bloodMust(t, err, "presign GET")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, get.URL, nil)
	bloodMust(t, err, "create signed request")
	req.Header = get.SignedHeader
	resp, err := (&http.Client{Transport: srv.tr, Timeout: 15 * time.Second}).Do(req)
	bloodMust(t, err, "signed GET")
	return resp
}

func bloodCheckSlowDown(t *testing.T, resp *http.Response) {
	t.Helper()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	bloodMust(t, err, "read body")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" || !strings.Contains(string(body), "<Code>SlowDown</Code>") {
		t.Fatalf("%s %s: status=%d retry=%q body=%s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
}

// Stop after the first bytes of a signed GET, with a receive window much
// smaller than the reply. The handler has finished, but the socket cannot
// accept the rest. A pipelined request may also pause polling temporarily.
func bloodPauseDownload(t *testing.T, client *s3.Client, bucket string, config *tls.Config, next string) (net.Conn, *bufio.Reader, *http.Response) {
	t.Helper()
	get, err := s3.NewPresignClient(client).PresignGetObject(t.Context(), &s3.GetObjectInput{
		Bucket: aws.String(bucket), Key: aws.String("key"),
	})
	bloodMust(t, err, "presign download")
	req, err := http.NewRequest(http.MethodGet, get.URL, nil)
	bloodMust(t, err, "build download")
	raw, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
	bloodMust(t, err, "dial download")
	t.Cleanup(func() { _ = raw.Close() })
	bloodMust(t, raw.(*net.TCPConn).SetReadBuffer(64<<10), "limit receive window")
	bloodMust(t, raw.SetDeadline(time.Now().Add(30*time.Second)), "download deadline")
	conn := raw
	if req.URL.Scheme == "https" {
		conn = tls.Client(raw, config)
	}
	if next == "close" {
		req.Close = true
	}
	var wire strings.Builder
	bloodMust(t, req.Write(&wire), "encode download")
	if next == "upload" {
		wire.WriteString("PUT /bucket/new HTTP/1.1\r\nHost: " + req.Host + "\r\nContent-Length: 32\r\nExpect: 100-continue\r\n\r\n")
	} else if next == "cold" {
		cold, err := s3.NewPresignClient(client).PresignGetObject(t.Context(), &s3.GetObjectInput{
			Bucket: aws.String(bucket), Key: aws.String("cold"),
		})
		bloodMust(t, err, "presign cold download")
		second, err := http.NewRequest(http.MethodGet, cold.URL, nil)
		bloodMust(t, err, "build cold request")
		second.Close = true
		bloodMust(t, second.Write(&wire), "encode cold download")
	} else if next == "download" {
		req.Close = true
		bloodMust(t, req.Write(&wire), "encode second download")
	} else if next == "pipeline" {
		wire.WriteString("GET /_stow/health HTTP/1.1\r\nHost: " + req.Host + "\r\nConnection: close\r\n\r\n")
	}
	_, err = io.WriteString(conn, wire.String())
	bloodMust(t, err, "send download")
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, req)
	bloodMust(t, err, "read download headers")
	bloodCheck(t, resp.StatusCode == http.StatusOK, "download: %s", resp.Status)
	_, err = r.Peek(1)
	bloodMust(t, err, "wait for body")
	return raw, r, resp
}

func TestBloodServeAdmissionUntilResponseDrain(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	body := strings.Repeat("01234567", 1<<20)
	for _, mode := range []string{"plain", "tls", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			srv := startBloodDownloads(t, binary, mode, "--max-concurrent-requests", "1")
			srv.seed("key", body)
			client, bucket, endpoint, config := srv.client, srv.bucket, srv.endpoint, srv.tr.TLSClientConfig
			for _, next := range []string{"keep", "pipeline", "abandon", "close"} {
				t.Run(next, func(t *testing.T) {
					raw, r, resp := bloodPauseDownload(t, client, bucket, config, next)
					assertBloodSlowDown(t, endpoint, http.MethodGet, "/_stow/health")
					assertBloodSlowDown(t, endpoint, http.MethodPut, "/bucket/new")
					if next == "abandon" {
						bloodMust(t, raw.Close(), "drop download")
					} else {
						got, err := io.ReadAll(resp.Body)
						bloodMust(t, err, "drain download")
						bloodMust(t, resp.Body.Close(), "close download")
						bloodCheck(t, string(got) == body, "wrong response (%d bytes)", len(got))
						if next == "pipeline" {
							follow, err := http.ReadResponse(r, nil)
							bloodMust(t, err, "read pipelined response")
							defer follow.Body.Close()
							bloodCheck(t, follow.StatusCode == http.StatusOK, "pipelined response: %s", follow.Status)
						}
					}
					bloodAwaitAdmission(t, endpoint)
				})
			}
		})
	}
}

// The two slots share 16 MiB of download allowance, independent of the
// request-body limit. A larger existing object must still work on its own.
func TestBloodServeSharedDownloadBudget(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, mode := range []string{"plain", "tls", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			srv := startBloodDownloads(t, binary, mode, "--max-concurrent-requests", "2", "--max-request-bytes", "20971520")
			client, bucket, endpoint, tr, seed := srv.client, srv.bucket, srv.endpoint, srv.tr, srv.seed
			seed("key", strings.Repeat("k", 12<<20))
			small := strings.Repeat("s", 4<<20)
			seed("exact", small)
			seed("over", small+"x")
			large := strings.Repeat("g", (16<<20)+1)
			seed("large", large)
			raw, _, _ := bloodPauseDownload(t, client, bucket, tr.TLSClientConfig, "keep")
			// One request slot remains. A byte refusal must leave it available.
			for _, key := range []string{"over", "large"} {
				resp := srv.get(t, key)
				bloodCheckSlowDown(t, resp)
				_ = resp.Body.Close()
				bloodCheck(t, bloodClientBody(t, t.Context(), client, bucket, "exact") == small, "exact budget")
			}
			bloodMust(t, raw.Close(), "drop download")
			// A body reader on a different shard may take a turn to notice EOF.
			bloodWaitUntil(t, 5*time.Second, func() bool {
				out, err := client.GetObject(t.Context(), &s3.GetObjectInput{
					Bucket: aws.String(bucket), Key: aws.String("large"),
				}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
				if err != nil {
					bloodCheck(t, strings.Contains(err.Error(), "SlowDown"), "retry: %v", err)
					return false
				}
				defer out.Body.Close()
				got, err := io.ReadAll(out.Body)
				bloodMust(t, err, "read exclusive reply")
				bloodCheck(t, string(got) == large, "exclusive reply length %d", len(got))
				return true
			})
			bloodAwaitAdmission(t, endpoint)
		})
	}
}

// Only local and retained reads can reserve a selected range. Workspace
// validators need a full-file digest even when the reply has no body.
func TestBloodServeDownloadSelectionUnderPressure(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, mode := range []string{"plain", "tls", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			srv := startBloodDownloads(t, binary, mode, "--max-concurrent-requests", "2", "--max-request-bytes", "16777216")
			srv.seed("key", strings.Repeat("a", 12<<20))
			raw, _, res := bloodPauseDownload(t, srv.client, srv.bucket, srv.tr.TLSClientConfig, "keep")
			defer raw.Close()
			tag := res.Header.Get("ETag")
			bloodCheck(t, tag != "", "missing validator")
			for _, tc := range []struct {
				span, match, none string
				want              int
			}{
				{"bytes=2-4194305", tag, "", 206},
				{"bytes=2-4194306", tag, "", 503},
				{"", "", tag, 304},
				{"", `"stale"`, "", 412},
				{"bytes=12582912-", "", "", 416},
			} {
				input := &s3.GetObjectInput{Bucket: aws.String(srv.bucket), Key: aws.String("key")}
				if tc.span != "" {
					input.Range = aws.String(tc.span)
				}
				if tc.match != "" {
					input.IfMatch = aws.String(tc.match)
				}
				if tc.none != "" {
					input.IfNoneMatch = aws.String(tc.none)
				}
				resp := srv.signedRead(t, input)
				want := tc.want
				if mode == "workspace" {
					want = 503
				}
				if want == 503 {
					bloodCheckSlowDown(t, resp)
				} else {
					data, err := io.ReadAll(resp.Body)
					bloodMust(t, err, "read selected response")
					bloodCheck(t, resp.StatusCode == want, "range=%q expected %d, got %s", tc.span, want, resp.Status)
					if want == 206 {
						bloodCheck(t, string(data) == strings.Repeat("a", 4<<20) && resp.Header.Get("Content-Range") == "bytes 2-4194305/12582912", "wrong range")
					}
					if want == 304 {
						bloodCheck(t, len(data) == 0 && resp.Header.Get("ETag") == tag, "wrong conditional reply")
					}
				}
				bloodMust(t, resp.Body.Close(), "close selected response")
			}
		})
	}
}
