package bloodapp

import (
	"bufio"
	"context"
	"fmt"
	"io"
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
	for _, tc := range []struct{ name, shards, exit string }{
		{"shards-1", "1", "normal"},
		{"shards-2", "2", "normal"},
		{"single-signal-drain", "1", "signal-drain"},
		{"signal-drain", "2", "signal-drain"},
		{"drop-client", "2", "drop-client"},
	} {
		t.Run(tc.name, func(t *testing.T) { bloodCheckGlobalConcurrency(t, tc.shards, tc.exit) })
	}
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

func bloodStartBlockedRead(t *testing.T, ctx context.Context, client *s3.Client, entered <-chan struct{}) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- bloodReadBlockedObject(ctx, client) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("GET returned before reaching upstream: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return done
}

func bloodHoldUpstreamGet(t *testing.T, upstreamURL string) (string, <-chan struct{}, func()) {
	t.Helper()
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
	return proxy.URL, entered, unblock
}

// Hold a real worker inside an upstream GET. The second connection can land on
// either reactor and must be refused before it can reach auth or the upstream.
func bloodCheckGlobalConcurrency(t *testing.T, shards, exit string) {
	t.Helper()
	upstreamURL, creds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, creds.AccessKeyID, creds.SecretAccessKey)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	bloodClientCreateBucket(t, ctx, up, "bucket")
	bloodClientPut(t, ctx, up, "key", "value")

	proxyURL, entered, unblock := bloodHoldUpstreamGet(t, upstreamURL)
	defer unblock()
	env := []string{
		"STOW_ENDPOINT=" + proxyURL,
		"STOW_ACCESS_KEY_ID=" + creds.AccessKeyID,
		"STOW_SECRET_ACCESS_KEY=" + creds.SecretAccessKey,
	}
	fields, cmd := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir(), "--mode", "run-through", "--http-shards", shards, "--max-concurrent-requests", "1")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	var awaitDrain func()
	if exit == "signal-drain" {
		awaitDrain = bloodObserveDrain(t, fields["endpoint"])
	}
	done := bloodStartBlockedRead(t, ctx, client, entered)
	if exit == "drop-client" {
		cancel()
		select {
		case err := <-done:
			bloodCheck(t, err != nil, "cancelled client unexpectedly received a reply")
		case <-time.After(3 * time.Second):
			t.Fatal("client did not close")
		}
	}
	for _, path := range []string{"/bucket/key", "/_stow/health"} {
		assertBloodSlowDown(t, fields["endpoint"], http.MethodGet, path)
	}
	assertBloodSlowDown(t, fields["endpoint"], http.MethodPut, "/bucket/next")
	if awaitDrain != nil {
		bloodMust(t, cmd.Process.Signal(syscall.SIGTERM), "request graceful shutdown")
		awaitDrain()
	}
	unblock()
	if exit == "drop-client" {
		bloodAwaitAdmission(t, fields["endpoint"])
		return
	}
	select {
	case err := <-done:
		bloodMust(t, err, "first GET")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if awaitDrain != nil {
		bloodWaitForShutdown(t, cmd)
		return
	}
	resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket/key"})
	bloodCheck(t, resp.StatusCode == http.StatusOK && body == "value", "post-release response status=%d body=%s", resp.StatusCode, body)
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
	// Each wire case gets a fresh one-slot listener. A previous connection
	// (even a successful health probe) can still own the permit on another
	// shard after the client reads the response. Never retry the PUT.
	limit := []string{"--max-request-bytes", "4"}
	for _, tc := range []struct{ name, headers, body string }{
		{"declared", "Content-Length: 5\r\n", ""},
		{"expect", "Content-Length: 32\r\nExpect: 100-continue\r\n", ""},
		{"chunked", "Transfer-Encoding: chunked\r\n", "3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n"},
		{"chunk-declaration", "Transfer-Encoding: chunked\r\n", "1000\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bloodCheckListeners(t, limit, func(t *testing.T, endpoint string) {
				conn, resp := bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key", tc.headers, tc.body)
				bloodCheckSizeError(t, resp)
				_ = conn.Close()
				bloodAwaitAdmission(t, endpoint)
			})
		})
	}
	t.Run("split-chunk", func(t *testing.T) {
		bloodCheckListeners(t, limit, func(t *testing.T, endpoint string) {
			conn, resp := bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key",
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
		})
	})
	t.Run("exact", func(t *testing.T) {
		bloodCheckListeners(t, limit, func(t *testing.T, endpoint string) {
			conn, resp := bloodRequestWire(t, http.MethodPut, endpoint+"/workspace/key", "Content-Length: 4\r\n", "abcd")
			defer conn.Close()
			defer resp.Body.Close()
			bloodCheck(t, resp.StatusCode == http.StatusForbidden, "exactly four bytes must reach authentication: %s", resp.Status)
		})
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

func TestBloodPartDigestAcrossCompetingCompletions(t *testing.T) {
	fields, _ := startTestBlood(t, nil, "serve", "--port=0", "--data-dir", t.TempDir(), "--max-bytes", "32")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	start := func() string {
		u, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("object")})
		bloodMust(t, err, "start upload")
		return "/bucket/object?uploadId=" + *u.UploadId
	}
	first, second := start(), start()
	upload := func(path, number, body, digest string, want int) string {
		t.Helper()
		req := bloodS3Request{method: "PUT", path: path + "&partNumber=" + number, body: body, headers: map[string]string{"Content-MD5": digest}}
		resp, raw := migrationRequest(t, fields, req, want)
		if want != 200 {
			return raw
		}
		return "<Part><PartNumber>" + number + "</PartNumber><ETag>" + resp.Header.Get("ETag") + "</ETag></Part>"
	}
	const hello = "XUFAKrxLKna5cZ2REBfFkg=="
	const empty = "1B2M2Y8AsgTpgAmY7PhCfg=="
	two := upload(first, "2", "", empty, 200)
	one := upload(first, "1", "hello", hello, 200)
	upload(second, "1", "", empty, 200)
	migrationRequest(t, fields, bloodS3Request{method: "DELETE", path: second}, 204)
	upload(second, "1", "wrong", empty, 404)
	upload(first, "1", strings.Repeat("x", 33), empty, 507)
	bloodCheck(t, strings.Contains(upload(first, "0", "wrong", empty, 400), "InvalidArgument"), "invalid part must precede MD5")
	complete := func(parts string) bloodS3Request {
		return bloodS3Request{method: "POST", path: first, body: "<CompleteMultipartUpload>" + parts + "</CompleteMultipartUpload>"}
	}
	migrationRequest(t, fields, complete(two+one), 400)
	// Both finishers select only part one. The losing request must see a retired upload.
	gate := make(chan struct{})
	var wg sync.WaitGroup
	var results [2]int
	for i := range results {
		wg.Go(func() {
			<-gate
			resp, _ := bloodSignedRequest(t, fields, complete(one))
			results[i] = resp.StatusCode
		})
	}
	close(gate)
	wg.Wait()
	bloodCheck(t, results == [2]int{200, 404} || results == [2]int{404, 200}, "completion statuses %v", results)
	_, got := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/object"}, 200)
	bloodCheck(t, got == "hello", "wrong completed part: %q", got)
}
