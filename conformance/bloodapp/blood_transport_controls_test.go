package bloodapp

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestBloodTransportRemoteConsent(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, name := range []string{"STOW_LOCAL_ACCESS_KEY_ID", "STOW_LOCAL_SECRET_ACCESS_KEY", "STOW_ADMIN_TOKEN"} {
		t.Setenv(name, "")
	}
	cert, key := bloodSelfSignedCert(t)
	for _, mode := range []string{"plain", "tls"} {
		t.Run(mode, func(t *testing.T) {
			// A documentation address makes an accidental bind attempt fail locally.
			base := []string{"serve", "--host", "192.0.2.1", "--port", "0", "--backend", "memory"}
			if mode == "tls" {
				base = append(base, "--tls-cert", cert, "--tls-key", key)
			}
			for _, tc := range []struct{ missing, want string }{
				{"consent", "pass --allow-insecure-remote"},
				{"access", "requires --access-key"},
				{"secret", "requires --access-key"},
				{"admin", "requires --admin-token"},
				{"blank-access", "requires --access-key"},
				{"blank-secret", "requires --access-key"},
			} {
				t.Run(tc.missing, func(t *testing.T) {
					args := append([]string{}, base...)
					if tc.missing != "consent" {
						args = append(args, "--allow-insecure-remote")
					}
					for _, field := range []string{"access", "secret", "admin"} {
						if field == tc.missing {
							continue
						}
						flag := "--" + field + "-key"
						if field == "admin" {
							flag = "--admin-token"
						}
						value := "local-test"
						if tc.missing == "blank-"+field {
							value = "  "
						}
						args = append(args, flag, value)
					}
					bloodRefuseServe(t, binary, tc.want, args...)
				})
			}
		})
	}
}

func bloodStartTransport(t *testing.T, mode string, tr *http.Transport, env []string, extra ...string) (map[string]string, *exec.Cmd) {
	t.Helper()
	args := []string{"serve", "--port", "0", "--backend", "memory", "--http-shards", "2"}
	t.Cleanup(tr.CloseIdleConnections)
	if mode == "tls" {
		cert, key := bloodSelfSignedCert(t)
		args = append(args, "--tls-cert", cert, "--tls-key", key)
		pem, err := os.ReadFile(cert)
		bloodMust(t, err, "read test certificate")
		roots := x509.NewCertPool()
		bloodCheck(t, roots.AppendCertsFromPEM(pem), "invalid test certificate")
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	}
	return startTestBlood(t, env, append(args, extra...)...)
}

func bloodTransportClient(fields map[string]string, tr *http.Transport) *s3.Client {
	opts := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"]).Options()
	opts.HTTPClient = &http.Client{Transport: tr, Timeout: 30 * time.Second}
	opts.RetryMaxAttempts = 1
	return s3.New(opts)
}

// Exercise the same signed operations and connection history on both transports.
// The generated certificate names localhost, while the ready URL uses a literal IP.
func TestBloodTransportConnectionHistory(t *testing.T) {
	for _, mode := range []string{"plain", "tls"} {
		t.Run(mode, func(t *testing.T) {
			tr := &http.Transport{MaxConnsPerHost: 1}
			fields, cmd := bloodStartTransport(t, mode, tr, nil)
			client := bloodTransportClient(fields, tr)
			var connections atomic.Int32
			ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					if !info.Reused {
						connections.Add(1)
					}
				},
			})
			bloodClientCreateBucket(t, ctx, client, "bucket")
			for i, size := range []int{7, 1 << 20, 1 << 20, 4 << 20, 4 << 20, 9} {
				body := strings.Repeat(string(rune('a'+i)), size)
				bloodClientPut(t, ctx, client, "key", body)
				got := bloodClientBody(t, ctx, client, "bucket", "key")
				bloodCheck(t, got == body, "transfer %d: got %d bytes, want %d", i, len(got), size)
			}
			bloodCheck(t, connections.Load() == 1, "opened %d connections", connections.Load())
			bloodSignalShutdown(t, cmd, syscall.SIGINT)
		})
	}
}

// A normal Go client hides interim 100 responses. Send only a head and read the
// very first reply so a rejected client is never told to upload a body.
func bloodRequestHead(t *testing.T, endpoint, method, path string) (net.Conn, *http.Response) {
	t.Helper()
	extra := ""
	if method == http.MethodPut {
		extra = "Content-Length: 32\r\nExpect: 100-continue\r\n"
	}
	return bloodRequestWire(t, method, endpoint+path, extra, "")
}

func bloodRequestWire(t *testing.T, method, target, headers, body string) (net.Conn, *http.Response) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	bloodMust(t, err, "request")
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	var conn net.Conn
	if req.URL.Scheme == "https" {
		// The test server has a fresh self-signed loopback certificate.
		conn, err = tls.DialWithDialer(dialer, "tcp", req.Host, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = dialer.Dial("tcp", req.Host)
	}
	bloodMust(t, err, "dial")
	t.Cleanup(func() { _ = conn.Close() })
	bloodMust(t, conn.SetDeadline(time.Now().Add(3*time.Second)), "set deadline")
	_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\n%sConnection: close\r\n\r\n%s", method, req.URL.RequestURI(), req.Host, headers, body)
	bloodMust(t, err, "write request head")
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	bloodMust(t, err, "read response")
	return conn, resp
}

func assertBloodSlowDown(t *testing.T, endpoint, method, path string) {
	t.Helper()
	conn, resp := bloodRequestHead(t, endpoint, method, path)
	defer conn.Close()
	defer resp.Body.Close()
	bloodCheckSlowDown(t, resp)
}

func bloodTransportPutURL(t *testing.T, client *s3.Client) string {
	t.Helper()
	put, err := s3.NewPresignClient(client).PresignPutObject(t.Context(), &s3.PutObjectInput{
		Bucket: aws.String("bucket"), Key: aws.String("key"),
	})
	bloodMust(t, err, "presign PUT")
	return put.URL
}

func TestBloodTransportLateChunkCannotReplaceObject(t *testing.T) {
	fields, _ := startTestBlood(t, nil, "serve", "--port", "0", "--backend", "memory", "--max-request-bytes", "4", "--http-shards", "1")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	bloodClientPut(t, t.Context(), client, "key", "seed")
	putURL := bloodTransportPutURL(t, client)
	req, err := http.NewRequest(http.MethodPut, putURL, nil)
	bloodMust(t, err, "build PUT")
	conn, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
	bloodMust(t, err, "dial")
	defer conn.Close()
	bloodMust(t, conn.SetDeadline(time.Now().Add(5*time.Second)), "set deadline")
	r := bufio.NewReader(conn)
	send := func(parts ...string) {
		t.Helper()
		for _, part := range parts {
			_, err := io.WriteString(conn, part)
			bloodMust(t, err, "send fragment")
		}
	}
	send("PUT "+req.URL.RequestURI()+" HTTP/1.1\r\nHost: "+req.Host+"\r\n", "Transfer-Encoding: chunked\r\nExpect: 100-continue\r\n\r\n")
	resp, err := http.ReadResponse(r, req)
	bloodMust(t, err, "read continue")
	_ = resp.Body.Close()
	bloodCheck(t, resp.StatusCode == 100, "expected Continue: %s", resp.Status)
	send("4\r\nab", "cd\r\n", "100", "0\r\n")
	resp, err = http.ReadResponse(r, req)
	bloodMust(t, err, "read late refusal")
	defer resp.Body.Close()
	bloodCheck(t, resp.StatusCode == 413 && resp.Close, "late refusal: %s close=%v", resp.Status, resp.Close)
	bloodCheck(t, bloodClientBody(t, t.Context(), client, "bucket", "key") == "seed", "rejected PUT published bytes")
}

func TestBloodTransportCachedSelection(t *testing.T) {
	endpoint, creds := startTestUpstream(t)
	up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	bloodClientPut(t, t.Context(), up, "key", "cached")
	fields, _ := startTestBlood(t, bloodRunThroughEnv(endpoint), "serve", "--port=0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode=run-through")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	get := func(method string, headers map[string]string) (*http.Response, string) {
		return bloodSignedRequest(t, fields, bloodS3Request{method: method, path: "/bucket/key", headers: headers})
	}
	full, body := get("GET", nil)
	tag := full.Header.Get("ETag")
	bloodCheck(t, full.StatusCode == 200 && body == "cached" && tag != "", "cache fill: %s", full.Status)
	for _, tc := range []struct {
		method       string
		headers      map[string]string
		status       int
		contentRange string
	}{
		{"HEAD", nil, 200, ""},
		{"GET", map[string]string{"Range": "bytes=1-3", "If-Match": tag}, 206, "bytes 1-3/6"},
		{"GET", map[string]string{"Range": "bytes=6-", "If-None-Match": tag}, 304, ""},
		{"GET", map[string]string{"Range": "bytes=6-", "If-Match": `"stale"`}, 412, ""},
		{"GET", map[string]string{"Range": "bytes=6-"}, 416, "bytes */6"},
	} {
		resp, body := get(tc.method, tc.headers)
		bloodCheck(t, resp.StatusCode == tc.status && resp.Header.Get("Content-Range") == tc.contentRange, "want %d got %s range=%q", tc.status, resp.Status, resp.Header.Get("Content-Range"))
		if tc.status == 206 {
			bloodCheck(t, body == "ach", "range: %q", body)
		}
		if tc.method == "HEAD" {
			bloodCheck(t, body == "" && resp.ContentLength == 6, "HEAD length=%d", resp.ContentLength)
		}
	}
}

// An idle keep-alive closes as the reactor starts draining. The shared
// listener stays open until the last worker finishes, so a fresh TCP
// connection can still sit in the backlog. Require EOF on the established
// connection before checking that new work no longer gets an HTTP reply.
func bloodObserveDrain(t *testing.T, endpoint string) func() {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, endpoint+"/_stow/health", nil)
	bloodMust(t, err, "build drain probe")
	conn, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
	bloodMust(t, err, "connect drain probe")
	t.Cleanup(func() { _ = conn.Close() })
	bloodMust(t, conn.SetDeadline(time.Now().Add(3*time.Second)), "probe deadline")
	bloodMust(t, req.Write(conn), "send drain probe")
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req)
	bloodMust(t, err, "read drain probe")
	_, err = io.Copy(io.Discard, resp.Body)
	bloodMust(t, err, "drain probe body")
	bloodMust(t, resp.Body.Close(), "close probe body")
	bloodCheck(t, resp.StatusCode == http.StatusOK && !resp.Close, "expected keep-alive: %s close=%t", resp.Status, resp.Close)
	return func() {
		bloodMust(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)), "idle deadline")
		_, err := reader.ReadByte()
		bloodCheck(t, err == io.EOF, "idle client during drain: %v", err)
		fresh := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 250 * time.Millisecond}
		bloodWaitUntil(t, 3*time.Second, func() bool {
			reply, err := fresh.Get(req.URL.String())
			if err != nil {
				return true
			}
			defer reply.Body.Close()
			bloodCheckSlowDown(t, reply)
			return false
		})
	}
}

// Interrupt an admitted PUT before the final bytes arrive. Reopening the
// same directory checks both listener shutdown and storage lock release.
func TestBloodTransportStopDuringUpload(t *testing.T) {
	for _, shards := range []string{"1", "2"} {
		t.Run(shards, func(t *testing.T) {
			args := []string{"serve", "--port", "0", "--data-dir", t.TempDir(), "--http-shards", shards}
			fields, cmd := startTestBlood(t, nil, args...)
			client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			bloodClientPut(t, t.Context(), client, "key", "original")
			putURL := bloodTransportPutURL(t, client)
			conn, resp := bloodRequestWire(t, "PUT", putURL, "Content-Length: 32\r\nExpect: 100-continue\r\n", "")
			_ = resp.Body.Close()
			bloodCheck(t, resp.StatusCode == 100, "expected Continue: %s", resp.Status)
			_, err := io.WriteString(conn, "partial")
			bloodMust(t, err, "send partial PUT")
			bloodMust(t, cmd.Process.Signal(syscall.SIGTERM), "signal")
			_ = conn.Close()
			bloodWaitForShutdown(t, cmd)
			ready, _ := startTestBlood(t, nil, args...)
			reopened := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
			bloodCheck(t, bloodClientBody(t, t.Context(), reopened, "bucket", "key") == "original", "partial PUT published bytes")
		})
	}
}
