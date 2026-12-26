package bloodapp

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestBloodServeGlobalConcurrencyLimitAcrossShards(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, shards := range []string{"1", "2"} {
		t.Run("shards-"+shards, func(t *testing.T) {
			bloodCheckGlobalConcurrency(t, shards, false)
		})
	}
	t.Run("signal-drain", func(t *testing.T) { bloodCheckGlobalConcurrency(t, "2", true) })
}

func bloodReadBlockedObject(ctx context.Context, client *s3.Client) error {
	out, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")}, func(o *s3.Options) {
		o.RetryMaxAttempts = 1
	})
	if err != nil {
		return err
	}
	defer out.Body.Close()
	body, err := io.ReadAll(out.Body)
	if err == nil && string(body) != "value" {
		return fmt.Errorf("body = %q", body)
	}
	return err
}

// Hold a real worker inside an upstream GET. The second connection can land on
// either reactor and must be refused before it can reach auth or the upstream.
func bloodCheckGlobalConcurrency(t *testing.T, shards string, drain bool) {
	t.Helper()
	upstreamURL, creds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, creds.AccessKeyID, creds.SecretAccessKey)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "value")

	target, err := url.Parse(upstreamURL)
	bloodMust(t, err, "parse upstream")
	backend := httputil.NewSingleHostReverseProxy(target)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/key") {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	env := []string{
		"STOW_ENDPOINT=" + proxy.URL,
		"STOW_ACCESS_KEY_ID=" + creds.AccessKeyID,
		"STOW_SECRET_ACCESS_KEY=" + creds.SecretAccessKey,
	}
	fields, cmd := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--http-shards", shards, "--max-concurrent-requests", "1")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	done := make(chan error, 1)
	go func() { done <- bloodReadBlockedObject(ctx, client) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("GET returned before reaching upstream: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, path := range []string{"/bucket/key", "/_stow/health"} {
		assertBloodSlowDown(t, fields["endpoint"], http.MethodGet, path)
	}
	assertBloodSlowDown(t, fields["endpoint"], http.MethodPut, "/bucket/next")
	if drain {
		bloodMust(t, cmd.Process.Signal(syscall.SIGTERM), "request graceful shutdown")
		// Wait until the reactors have stopped accepting new work before
		// allowing the already admitted GET to produce its reply.
		probe := &http.Client{Timeout: 250 * time.Millisecond}
		bloodWaitUntil(t, 3*time.Second, func() bool {
			resp, err := probe.Get(fields["endpoint"] + "/_stow/health")
			if err != nil {
				return true
			}
			_ = resp.Body.Close()
			return false
		})
	}
	unblock()
	select {
	case err := <-done:
		bloodMust(t, err, "first GET")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if drain {
		bloodWaitForShutdown(t, cmd)
		return
	}
	resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == http.StatusOK && body == "value", "post-release response status=%d body=%s", resp.StatusCode, body)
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

func bloodCheckSlowDown(t *testing.T, resp *http.Response) {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	bloodMust(t, err, "read body")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" || !strings.Contains(string(body), "<Code>SlowDown</Code>") {
		t.Fatalf("%s %s: status=%d retry=%q body=%s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
}

func TestBloodServeAdmissionWhileReadingBody(t *testing.T) {
	bloodCheckListeners(t, nil, bloodCheckAbandonedUpload)
}

func bloodCheckListeners(t *testing.T, extra []string, check func(*testing.T, string)) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, mode := range []string{"plain", "tls", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			args := append([]string{"--max-concurrent-requests", "1"}, extra...)
			var endpoint string
			if mode == "workspace" {
				fixture := prepareBloodWorkspaceServe(t, binary)
				ready, _ := startBloodWorkspaceServe(t, binary, fixture, args...)
				endpoint, _ = bloodWorkspaceClientFromReady(t, ready)
			} else {
				if mode == "tls" {
					cert, key := bloodSelfSignedCert(t)
					args = append(args, "--tls-cert", cert, "--tls-key", key)
				}
				args = append([]string{"serve", "--port", "0", "--data-dir", t.TempDir(), "--http-shards", "2"}, args...)
				fields, _ := startTestBlood(t, nil, args...)
				endpoint = fields["endpoint"]
			}
			check(t, endpoint)
		})
	}
}

func TestBloodServeRequestSizeBeforeAuth(t *testing.T) {
	bloodCheckListeners(t, []string{"--max-request-bytes", "4"}, func(t *testing.T, endpoint string) {
		// Reject a declaration one byte over the limit without waiting for a body.
		conn, resp := bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key",
			"Content-Length: 5\r\n", "")
		bloodCheckSizeError(t, resp)
		_ = conn.Close()
		// A larger declaration with Expect must get XML before any 100 Continue.
		conn, resp = bloodRequestHead(t, endpoint, http.MethodPut, "/workspace/key")
		bloodCheckSizeError(t, resp)
		_ = conn.Close()
		conn, resp = bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key",
			"Transfer-Encoding: chunked\r\n", "3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n")
		bloodCheckSizeError(t, resp)
		_ = conn.Close()
		// The declared size of this chunk already exceeds the entire limit.
		conn, resp = bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key",
			"Transfer-Encoding: chunked\r\n", "1000\r\n")
		bloodCheckSizeError(t, resp)
		_ = conn.Close()
		conn, resp = bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key",
			"Transfer-Encoding: chunked\r\nExpect: 100-continue\r\n", "")
		_ = resp.Body.Close()
		bloodCheck(t, resp.StatusCode == http.StatusContinue, "chunked PUT: %s", resp.Status)
		_, err := io.WriteString(conn, "1000\r\n")
		bloodMust(t, err, "write chunk declaration")
		resp, err = http.ReadResponse(bufio.NewReader(conn), resp.Request)
		bloodMust(t, err, "read split chunk response")
		// The parser closes after a late refusal; peer EOF releases the permit.
		bloodCheck(t, resp.StatusCode == http.StatusRequestEntityTooLarge && resp.Close, "late chunk refusal: %s", resp.Status)
		_ = resp.Body.Close()
		_ = conn.Close()
		bloodAwaitAdmission(t, endpoint)
		conn, resp = bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key", "Content-Length: 4\r\n", "abcd")
		defer conn.Close()
		defer resp.Body.Close()
		bloodCheck(t, resp.StatusCode == http.StatusForbidden, "exactly four bytes must reach authentication: %s", resp.Status)
	})
}

func bloodCheckSizeError(t *testing.T, resp *http.Response) {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	bloodMust(t, err, "read size error")
	bloodCheck(t, resp.StatusCode == http.StatusBadRequest && strings.Contains(string(body), "<Code>EntityTooLarge</Code>"),
		"oversize response: %s %s", resp.Status, body)
}

func bloodCheckAbandonedUpload(t *testing.T, endpoint string) {
	t.Helper()
	for range 2 {
		conn, resp := bloodRequestHead(t, endpoint, http.MethodPut, "/workspace/unfinished")
		_ = resp.Body.Close()
		bloodCheck(t, resp.StatusCode == http.StatusContinue, "initial PUT: %s", resp.Status)
		_, err := io.WriteString(conn, "partial")
		bloodMust(t, err, "write partial body")
		assertBloodSlowDown(t, endpoint, http.MethodPut, "/workspace/another")
		assertBloodSlowDown(t, endpoint, http.MethodGet, "/_stow/health")
		_ = conn.Close()

		bloodAwaitAdmission(t, endpoint)
	}
}

// Another shard can accept a request before the first observes EOF and releases the slot.
func bloodAwaitAdmission(t *testing.T, endpoint string) {
	t.Helper()
	bloodWaitUntil(t, 3*time.Second, func() bool {
		probe, result := bloodRequestHead(t, endpoint, http.MethodGet, "/_stow/health")
		defer probe.Close()
		defer result.Body.Close()
		if result.StatusCode == http.StatusOK {
			return true
		}
		bloodCheckSlowDown(t, result)
		return false
	})
}

func TestBloodWorkspaceServeConcurrentRequests(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, slots := range []int{8, 2} {
		t.Run(fmt.Sprintf("free-slots-%d", slots), func(t *testing.T) {
			fixture := prepareBloodWorkspaceServe(t, binary)
			// The fixture starts with seed.txt.
			ready, _ := startBloodWorkspaceServe(t, binary, fixture, "--max-objects", fmt.Sprint(slots+1))
			_, client := bloodWorkspaceClientFromReady(t, ready)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			errs := make([]error, 8)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range errs {
				wg.Go(func() {
					<-start
					key := fmt.Sprintf("concurrent/%d.txt", i)
					_, errs[i] = client.PutObject(ctx, &s3.PutObjectInput{
						Bucket: aws.String(fixture.bucket), Key: aws.String(key), Body: strings.NewReader(key),
						Metadata: map[string]string{"owner": key},
					}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
				})
			}
			close(start)
			wg.Wait()
			written := bloodCheckWorkspaceWrites(t, ctx, client, fixture, errs)
			bloodCheck(t, written == slots, "accepted %d PUTs with %d free object slots", written, slots)
		})
	}
}

func bloodCheckWorkspaceWrites(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture, errs []error) int {
	t.Helper()
	written := 0
	for i, err := range errs {
		key := fmt.Sprintf("concurrent/%d.txt", i)
		body, readErr := os.ReadFile(filepath.Join(fixture.root, key))
		if err != nil {
			bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage" && os.IsNotExist(readErr), "%s: PUT %v; disk read %v", key, err, readErr)
			continue
		}
		written++
		bloodCheck(t, readErr == nil && string(body) == key, "%s disk body=%q err=%v", key, body, readErr)
		head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String(key)})
		bloodMust(t, err, "head "+key)
		bloodCheck(t, head.Metadata["owner"] == key, "%s lost metadata: %v", key, head.Metadata)
	}
	return written
}

func TestBloodWorkspaceServeConcurrentMultipartLimit(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		bloodCheck(t, record["max_multipart_uploads"] == float64(1024), "new workspace cap=%v", record["max_multipart_uploads"])
		record["max_multipart_uploads"] = 2
	})
	_, err := runBloodWorkspaceCLI(t, "workspace", "resume", "--id", fixture.workspace, "--registry-dir", fixture.registry)
	bloodMust(t, err, "resume with persisted upload cap")
	ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
	bloodCheck(t, ready["max_multipart_uploads"] == float64(2), "served cap=%v", ready["max_multipart_uploads"])
	_, client := bloodWorkspaceClientFromReady(t, ready)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String(fixture.bucket), Key: aws.String("seed.txt")}
	ids := bloodRaceMultipartCreates(t, ctx, client, input)
	bloodCheck(t, len(ids) == 2, "accepted %d uploads (limit 2)", len(ids))
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)

	// Opening over quota must preserve both existing uploads for recovery.
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["max_multipart_uploads"] = 1
	})
	bloodRefuseWorkspaceServe(t, binary, fixture, "quota")
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["max_multipart_uploads"] = 2
	})
	ready, _ = startBloodWorkspaceServe(t, binary, fixture)
	_, client = bloodWorkspaceClientFromReady(t, ready)
	stored, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: input.Bucket})
	bloodMust(t, err, "list persisted uploads")
	bloodCheck(t, len(stored.Uploads) == 2, "persisted uploads: %v", stored.Uploads)
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: input.Bucket, Key: aws.String("wrong"), UploadId: ids[0]})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "NoSuchUpload", "wrong-key abort: %v", err)
	_, err = client.CreateMultipartUpload(ctx, input)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "failed abort freed a slot: %v", err)
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: input.Bucket, Key: input.Key, UploadId: ids[0]})
	bloodMust(t, err, "abort existing upload")
	_, err = client.CreateMultipartUpload(ctx, input)
	bloodMust(t, err, "reuse freed upload slot")
}

func bloodRaceMultipartCreates(t *testing.T, ctx context.Context, client *s3.Client, input *s3.CreateMultipartUploadInput) []*string {
	t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	var results [8]*s3.CreateMultipartUploadOutput
	var errs [8]error
	for i := range results {
		wg.Go(func() {
			<-start
			results[i], errs[i] = client.CreateMultipartUpload(ctx, input, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
		})
	}
	close(start)
	wg.Wait()
	var ids []*string
	for i, err := range errs {
		if err != nil {
			bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "concurrent initiate: %v", err)
			continue
		}
		ids = append(ids, results[i].UploadId)
	}
	return ids
}

func bloodRefuseWorkspaceServe(t *testing.T, binary string, fixture bloodWorkspaceServeFixture, want string, extra ...string) {
	t.Helper()
	args := []string{"workspace", "serve", "--id", fixture.workspace, "--registry-dir", fixture.registry}
	bloodRefuseServe(t, binary, want, append(args, extra...)...)
}

func TestBloodWorkspaceServeReconcilesStagedUploads(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String(fixture.bucket), Key: aws.String("new.txt")}
	created, err := client.CreateMultipartUpload(t.Context(), input)
	bloodMust(t, err, "create multipart")
	_, err = client.UploadPart(t.Context(), &s3.UploadPartInput{
		Bucket: input.Bucket, Key: input.Key, UploadId: created.UploadId,
		PartNumber: aws.Int32(1), Body: strings.NewReader("part"),
	})
	bloodMust(t, err, "stage part")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodRefuseWorkspaceServe(t, binary, fixture, "quota", "--max-bytes", "7")
	ready, cmd = startBloodWorkspaceServe(t, binary, fixture, "--max-bytes", "8")
	_, client = bloodWorkspaceClientFromReady(t, ready)
	parts, err := client.ListParts(t.Context(), &s3.ListPartsInput{Bucket: input.Bucket, Key: input.Key, UploadId: created.UploadId})
	bloodMust(t, err, "reopen parts")
	bloodCheck(t, len(parts.Parts) == 1, "reopen parts: %v", parts.Parts)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	dir := filepath.Join(fixture.root, ".stow", "multipart", *created.UploadId)
	manifest := filepath.Join(dir, "upload.json")
	owner, err := os.ReadFile(manifest)
	bloodMust(t, err, "read upload owner")
	bloodMust(t, os.Remove(manifest), "remove upload owner")
	bloodRefuseWorkspaceServe(t, binary, fixture, "multipart")
	bloodMust(t, os.WriteFile(manifest, owner, 0o600), "repair upload owner")
	partFile := filepath.Join(dir, "part-1")
	part, err := os.ReadFile(partFile)
	bloodMust(t, err, "read acknowledged part")
	bloodMust(t, os.WriteFile(partFile, part[:len(part)-1], 0o600), "truncate part")
	bloodRefuseWorkspaceServe(t, binary, fixture, "multipart")
	bloodMust(t, os.WriteFile(partFile, part, 0o600), "repair part")
	bloodMust(t, os.WriteFile(manifest, []byte("{"), 0o600), "break upload manifest")
	bloodRefuseWorkspaceServe(t, binary, fixture, "multipart")
	data, err := os.ReadFile(manifest)
	bloodMust(t, err, "read broken upload manifest")
	bloodCheck(t, string(data) == "{", "corrupt manifest overwritten")
}

func TestBloodServeMultipartLimitAcrossBuckets(t *testing.T) {
	fields, _ := startTestBlood(t, nil, "serve", "--port", "0", "--memory")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	bloodClientCreateBucket(t, ctx, client, "one")
	bloodClientCreateBucket(t, ctx, client, "two")
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String("one"), Key: aws.String("same")}
	var uploadID *string
	for range 1024 {
		out, err := client.CreateMultipartUpload(ctx, input)
		bloodMust(t, err, "initiate within limit")
		uploadID = out.UploadId
	}
	other := &s3.CreateMultipartUploadInput{Bucket: aws.String("two"), Key: input.Key}
	_, err := client.CreateMultipartUpload(ctx, other)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "1025th upload: %v", err)
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: input.Bucket, Key: input.Key, UploadId: uploadID})
	bloodMust(t, err, "abort")
	_, err = client.CreateMultipartUpload(ctx, other)
	bloodMust(t, err, "reuse slot in second bucket")
}
