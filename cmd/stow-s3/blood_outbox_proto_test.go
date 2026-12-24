package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/internal/auth"
	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
	"github.com/chester-hill-solutions/stow-s3/internal/s3api"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

func startTestUpstream(t *testing.T) (string, auth.Credentials) {
	t.Helper()
	creds := auth.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	srv, err := s3api.New(s3api.Config{Store: storage.NewMemoryStore(), Auth: s3api.SigV4Auth(auth.NewVerifier("us-east-1"), creds), Host: "127.0.0.1", Port: 0, Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ListenAndServe() }()
	deadline := time.Now().Add(3 * time.Second)
	for srv.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.Addr() == "" {
		t.Fatal("upstream did not bind")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return "http://" + srv.Addr(), creds
}

func startTestBlood(t *testing.T, extraEnv []string, args ...string) (map[string]string, *exec.Cmd) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	cmd := exec.Command(binary, args...)
	cmd.Env = append(envWithout("STOW_"), extraEnv...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "STOW_READY ") {
				ready <- sc.Text()
				return
			}
		}
		close(ready)
	}()
	select {
	case line, ok := <-ready:
		if !ok {
			t.Fatal("blood exited before ready")
		}
		fields := parseReadyFields(line)
		return fields, cmd
	case <-time.After(10 * time.Second):
		t.Fatal("blood did not report ready")
		return nil, nil
	}
}

func s3TestClient(endpoint, ak, sk string) *s3.Client {
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider(ak, sk, "")}
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.BaseEndpoint = aws.String(endpoint); o.UsePathStyle = true })
}

func bloodOutboxGoWritesBloodReads(t *testing.T) {
	t.Helper()
	// Direction 1: Go writes native protobuf, Blood reads it.
	cacheDir := t.TempDir()
	path := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Enqueue(runthrough.OutboxEntry{ID: "outbox-7", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "key", CreatedAt: time.Now().UTC(), Attempts: 1, Attempted: true, Terminal: true, LastError: "precondition failed"}); err != nil {
		t.Fatal(err)
	}
	_ = out.Close()
	fields, _ := startTestBlood(t, []string{"STOW_ENDPOINT=http://127.0.0.1:1", "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK"}, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", cacheDir, "--offline")
	endpoint := fields["endpoint"]
	resp, err := http.Get(endpoint + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var inspect struct {
		OutboxTerminal int              `json:"outbox_terminal"`
		OutboxEntries  []map[string]any `json:"outbox_entries"`
	}
	if err := json.Unmarshal(body, &inspect); err != nil {
		t.Fatalf("inspect: %v %s", err, body)
	}
	if inspect.OutboxTerminal != 1 || len(inspect.OutboxEntries) != 1 || inspect.OutboxEntries[0]["id"] != "outbox-7" {
		t.Fatalf("inspect = %+v", inspect)
	}
}

func assertBloodOutboxGoReads(t *testing.T, protoPath string) {
	t.Helper()
	raw, err := os.ReadFile(protoPath)
	if err != nil {
		t.Fatalf("read outbox: %v", err)
	}
	if len(raw) < 8 || string(raw[:8]) != "STOWOUT4" {
		t.Fatalf("outbox prefix: %q", raw[:min(12, len(raw))])
	}
	goOut, err := runthrough.NewFileOutbox(protoPath)
	if err != nil {
		t.Fatalf("Go cannot open Blood protobuf outbox: %v", err)
	}
	entries, err := goOut.PendingSnapshot()
	if err != nil {
		t.Fatalf("Go snapshot: %v", err)
	}
	if len(entries) != 1 || entries[0].Key != "key" || !entries[0].Terminal || entries[0].LastError == "" {
		t.Fatalf("Go entries = %+v", entries)
	}
}

func bloodOutboxBloodWritesGoReads(t *testing.T) {
	t.Helper()
	// Direction 2: Blood writes native protobuf after a live-write conflict, Go reads it.
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	if _, err := up.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("upstream")}); err != nil {
		t.Fatalf("precreate: %v", err)
	}
	cache2 := t.TempDir()
	target, err := url.Parse(upstreamURL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	upstreamProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte("<Error><Code>PreconditionFailed</Code></Error>"))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(upstreamProxy.Close)
	bfields, _ := startTestBlood(t, []string{
		"STOW_ENDPOINT=" + upstreamProxy.URL, "STOW_ACCESS_KEY_ID=" + upstreamCreds.AccessKeyID, "STOW_SECRET_ACCESS_KEY=" + upstreamCreds.SecretAccessKey,
	}, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", cache2, "--allow-live-writes")
	if bfields["access_key"] == "" || bfields["secret_key"] == "" {
		t.Fatalf("blood ready fields: %+v", bfields)
	}
	bloodClient := s3TestClient(bfields["endpoint"], bfields["access_key"], bfields["secret_key"])
	if _, err := bloodClient.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatalf("blood create bucket: %v", err)
	}
	if _, err := bloodClient.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("local")}); err != nil {
		t.Fatalf("put through blood: %v", err)
	}
	assertBloodOutboxGoReads(t, filepath.Join(cache2, "outbox.json"))
}

func TestBloodOutboxProtoReadAndWrite(t *testing.T) {
	bloodOutboxGoWritesBloodReads(t)
	bloodOutboxBloodWritesGoReads(t)
}

func TestBloodOutboxProtoPreparedAndFencingRoundTrip(t *testing.T) {
	cacheDir := t.TempDir()
	path := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Enqueue(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "active", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	prepared, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-2", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "prepared", PreviousVersion: "previous-1"}, "owner-1", time.Hour)
	if err != nil || prepared.PreparedToken == 0 {
		t.Fatalf("prepare owned=%+v err=%v", prepared, err)
	}
	if err := out.SaveUpstreamState("bucket", "active", runthrough.UpstreamState{ETag: "etag-active"}); err != nil {
		t.Fatal(err)
	}
	if err := out.SaveUpstreamState("bucket", "absent", runthrough.UpstreamState{Absent: true}); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	fields, _ := startTestBlood(t, []string{"STOW_ENDPOINT=http://127.0.0.1:1", "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK"}, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", cacheDir, "--offline", "--admin-token", "admin-secret")
	endpoint := fields["endpoint"]
	resp, err := http.Get(endpoint + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var inspect struct {
		OutboxPending  int              `json:"outbox_pending"`
		OutboxEntries  []map[string]any `json:"outbox_entries"`
		OutboxPrepared []map[string]any `json:"outbox_prepared"`
	}
	if err := json.Unmarshal(body, &inspect); err != nil {
		t.Fatalf("inspect: %v %s", err, body)
	}
	if inspect.OutboxPending != 1 || len(inspect.OutboxEntries) != 1 || inspect.OutboxEntries[0]["id"] != "outbox-1" || len(inspect.OutboxPrepared) != 1 || inspect.OutboxPrepared[0]["id"] != "outbox-2" || inspect.OutboxPrepared[0]["prepared"] != true {
		t.Fatalf("inspect=%s", body)
	}
	discardReq, _ := http.NewRequest(http.MethodPost, endpoint+"/_stow/outbox/discard?id=outbox-1", nil)
	discardReq.Header.Set("X-Stow-Admin", "admin-secret")
	discardResp, err := http.DefaultClient.Do(discardReq)
	if err != nil || discardResp.StatusCode != 200 {
		body, _ := io.ReadAll(discardResp.Body)
		t.Fatalf("discard status=%v body=%q err=%v", discardResp.StatusCode, body, err)
	}
	_ = discardResp.Body.Close()
	reopened, err := runthrough.NewFileOutbox(path)
	if err != nil {
		t.Fatalf("Go rereads Blood-written outbox: %v", err)
	}
	preparedEntries, err := reopened.PreparedSnapshot()
	if err != nil || len(preparedEntries) != 1 || preparedEntries[0].ID != "outbox-2" || preparedEntries[0].PreparedToken != prepared.PreparedToken || preparedEntries[0].PreparedOwner != "owner-1" || preparedEntries[0].PreparedUntil.IsZero() || preparedEntries[0].PreviousVersion != "previous-1" {
		t.Fatalf("prepared after Blood write=%+v err=%v", preparedEntries, err)
	}
	activeState, known, err := reopened.UpstreamState("bucket", "active")
	if err != nil || !known || activeState.ETag != "etag-active" || activeState.Absent || activeState.Unknown {
		t.Fatalf("active provenance=%+v known=%v err=%v", activeState, known, err)
	}
	absentState, known, err := reopened.UpstreamState("bucket", "absent")
	if err != nil || !known || !absentState.Absent || absentState.ETag != "" {
		t.Fatalf("absent provenance=%+v known=%v err=%v", absentState, known, err)
	}
	next, err := reopened.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-3", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "next"}, "owner-2", time.Hour)
	if err != nil || next.PreparedToken <= prepared.PreparedToken {
		t.Fatalf("fencing token not preserved: prior=%d next=%+v err=%v", prepared.PreparedToken, next, err)
	}
}

func TestBloodOutboxRecoversGoOriginPreparedIntents(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	localStore, err := blood.NewFilesystemStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := localStore.CreateBucket(ctx, "bucket"); err != nil {
		t.Fatal(err)
	}
	meta, err := localStore.PutObject(ctx, "bucket", "changed", strings.NewReader("changed"), storage.PutOptions{})
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := localStore.PutObject(ctx, "bucket", "unchanged", strings.NewReader("unchanged"), storage.PutOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := localStore.Close(); err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	outPath := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "changed", PreviousVersion: "previous-version", UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if _, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-2", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "missing", PreviousVersion: "previous-version", UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if _, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-3", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "unchanged", PreviousVersion: unchanged.VersionID, UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	liveOwner := "stow-" + strconv.Itoa(os.Getpid()) + "-prepared"
	live, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-4", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "live-key", UpstreamAbsent: true}, liveOwner, time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	fields, _ := startTestBlood(t, []string{
		"STOW_ENDPOINT=http://127.0.0.1:1", "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK",
	}, "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--offline", "--admin-token", "admin-secret")
	resp, err := http.Get(fields["endpoint"] + "/_stow/inspect")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var inspect struct {
		OutboxPending  int              `json:"outbox_pending"`
		OutboxEntries  []map[string]any `json:"outbox_entries"`
		OutboxPrepared []map[string]any `json:"outbox_prepared"`
	}
	if err := json.Unmarshal(body, &inspect); err != nil {
		t.Fatalf("inspect: %v %s", err, body)
	}
	if inspect.OutboxPending != 1 || len(inspect.OutboxEntries) != 1 || inspect.OutboxEntries[0]["id"] != "outbox-1" || len(inspect.OutboxPrepared) != 1 || inspect.OutboxPrepared[0]["id"] != "outbox-4" {
		t.Fatalf("inspect after recovery=%s", body)
	}
	reopened, err := runthrough.NewFileOutbox(outPath)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := reopened.PendingSnapshot()
	if err != nil || len(pending) != 1 || pending[0].ID != "outbox-1" || pending[0].Version != meta.VersionID || pending[0].Prepared || pending[0].PreparedToken != 0 || pending[0].PreparedOwner != "" || pending[0].PreviousVersion != "previous-version" {
		t.Fatalf("pending after recovery=%+v err=%v want version=%q", pending, err, meta.VersionID)
	}
	prepared, err := reopened.PreparedSnapshot()
	if err != nil || len(prepared) != 1 || prepared[0].ID != live.ID || prepared[0].PreparedOwner != liveOwner || prepared[0].PreparedToken != live.PreparedToken {
		t.Fatalf("prepared after recovery=%+v err=%v", prepared, err)
	}
}

func TestBloodOutboxRehydratesGoOriginPutPayload(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	if _, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")}); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	localStore, err := blood.NewFilesystemStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := localStore.CreateBucket(ctx, "bucket"); err != nil {
		t.Fatal(err)
	}
	if _, err := localStore.PutObject(ctx, "bucket", "key", strings.NewReader("go-local"), storage.PutOptions{ContentType: "text/plain", Metadata: map[string]string{"origin": "go"}}); err != nil {
		t.Fatal(err)
	}
	if rc, _, err := localStore.GetObject(ctx, "bucket", "key"); err != nil {
		t.Fatalf("local store get: %v", err)
	} else {
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(data) != "go-local" {
			t.Fatalf("local store round trip=%q", data)
		}
	}
	if err := localStore.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedStore, err := blood.NewFilesystemStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if rc, _, err := reopenedStore.GetObject(ctx, "bucket", "key"); err != nil {
		t.Fatalf("reopened local get: %v", err)
	} else {
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(data) != "go-local" {
			t.Fatalf("reopened local data=%q", data)
		}
	}
	_ = reopenedStore.Close()
	cacheDir := t.TempDir()
	outPath := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Enqueue(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "key", UpstreamAbsent: true, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	fields, _ := startTestBlood(t, []string{
		"STOW_ENDPOINT=" + upstreamURL, "STOW_ACCESS_KEY_ID=" + upstreamCreds.AccessKeyID, "STOW_SECRET_ACCESS_KEY=" + upstreamCreds.SecretAccessKey,
	}, "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--allow-live-writes", "--admin-token", "admin-secret")
	req, _ := http.NewRequest(http.MethodPost, fields["endpoint"]+"/_stow/outbox/retry", nil)
	req.Header.Set("X-Stow-Admin", "admin-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("retry response=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()
	got, err := up.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
	if err != nil {
		t.Fatalf("upstream get: %v", err)
	}
	body, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(body) != "go-local" {
		t.Fatalf("upstream body=%q", body)
	}
	reopened, err := runthrough.NewFileOutbox(outPath)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := reopened.PendingSnapshot()
	if err != nil || len(pending) != 0 {
		t.Fatalf("outbox pending after retry=%+v err=%v", pending, err)
	}
}
