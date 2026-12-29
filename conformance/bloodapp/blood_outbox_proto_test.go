package bloodapp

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
	"sync"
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

// Mirrored DELETE requires an origin that supports If-Match. Serialize all
// access to this fixture's private store so comparison and removal are atomic.
func startDeleteOrigin(t *testing.T) (string, auth.Credentials) {
	t.Helper()
	creds := auth.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	verify := s3api.SigV4Auth(auth.NewVerifier("us-east-1"), creds)
	store := storage.NewMemoryStore()
	t.Cleanup(func() { _ = store.Close() })
	srv, err := s3api.New(s3api.Config{Store: store, Auth: verify, Host: "127.0.0.1", Region: "us-east-1"})
	bloodMust(t, err, "create test origin")
	var mu sync.Mutex
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "DELETE" || r.Header.Get("If-Match") == "" {
			srv.ServeHTTP(w, r)
			return
		}
		if verify(r) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		obj, err := store.HeadObject(r.Context(), bucket, key)
		if err != nil || !storage.ETagEqual(obj.ETag, r.Header.Get("If-Match")) {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if err := store.DeleteObject(r.Context(), bucket, key); err != nil {
			t.Errorf("origin delete: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	return origin.URL, creds
}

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
	return startTestBinary(t, binary, extraEnv, args...)
}

func startTestBinary(t *testing.T, binary string, extraEnv []string, args ...string) (map[string]string, *exec.Cmd) {
	t.Helper()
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
			t.Fatalf("%s exited before ready", binary)
		}
		fields := parseReadyFields(line)
		return fields, cmd
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not report ready", binary)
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
	bloodCheckCommittedFailure(t, bfields)
	assertBloodOutboxGoReads(t, filepath.Join(cache2, "outbox.json"))
}

func TestBloodOutboxProtoReadAndWrite(t *testing.T) {
	bloodOutboxGoWritesBloodReads(t)
	bloodOutboxBloodWritesGoReads(t)
}

func TestBloodOutboxProtoPreparedAndFencingRoundTrip(t *testing.T) {
	cacheDir := t.TempDir()
	path := filepath.Join(cacheDir, "outbox.json")
	prepared := bloodOutboxPreparedFixture(t, path)
	fields, _ := startTestBlood(t, []string{"STOW_ENDPOINT=http://127.0.0.1:1", "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK"}, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", cacheDir, "--offline", "--admin-token", "admin-secret")
	endpoint := fields["endpoint"]
	pendingCount, entries, preparedEntries := bloodInspectOutbox(t, endpoint)
	bloodCheck(t, pendingCount == 1, "pending count=%d", pendingCount)
	bloodCheck(t, len(entries) == 1 && entries[0]["id"] == "outbox-1", "entries=%v", entries)
	bloodCheck(t, len(preparedEntries) == 1 && preparedEntries[0]["id"] == "outbox-2" && preparedEntries[0]["prepared"] == true, "prepared inspect=%v", preparedEntries)
	bloodAdminPost(t, endpoint+"/_stow/outbox/discard?id=outbox-1")
	reopened, err := runthrough.NewFileOutbox(path)
	bloodMust(t, err, "Go rereads Blood-written outbox")
	bloodCheckOutboxRoundTrip(t, reopened, prepared)
}

func bloodOutboxPreparedFixture(t *testing.T, path string) runthrough.OutboxEntry {
	t.Helper()
	out, err := runthrough.NewFileOutbox(path)
	bloodMust(t, err, "open outbox")
	_, err = out.Enqueue(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "active", CreatedAt: time.Now().UTC()})
	bloodMust(t, err, "enqueue active")
	prepared, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-2", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "prepared", PreviousVersion: "previous-1"}, "owner-1", time.Hour)
	bloodMust(t, err, "prepare owned")
	bloodCheck(t, prepared.PreparedToken != 0, "prepared token missing")
	bloodMust(t, out.SaveUpstreamState("bucket", "active", runthrough.UpstreamState{ETag: "etag-active"}), "save active provenance")
	bloodMust(t, out.SaveUpstreamState("bucket", "absent", runthrough.UpstreamState{Absent: true}), "save absent provenance")
	bloodMust(t, out.Close(), "close outbox")
	return prepared
}

func bloodCheckOutboxRoundTrip(t *testing.T, reopened *runthrough.FileOutbox, prepared runthrough.OutboxEntry) {
	t.Helper()
	preparedEntries, err := reopened.PreparedSnapshot()
	bloodMust(t, err, "prepared snapshot")
	bloodCheck(t, len(preparedEntries) == 1 && preparedEntries[0].ID == "outbox-2", "prepared after Blood write=%+v", preparedEntries)
	bloodCheck(t, preparedEntries[0].PreparedToken == prepared.PreparedToken && preparedEntries[0].PreparedOwner == "owner-1" && preparedEntries[0].PreviousVersion == "previous-1" && !preparedEntries[0].PreparedUntil.IsZero(), "prepared fields=%+v", preparedEntries[0])
	activeState, known, err := reopened.UpstreamState("bucket", "active")
	bloodMust(t, err, "active provenance")
	bloodCheck(t, known && activeState.ETag == "etag-active" && !activeState.Absent && !activeState.Unknown, "active provenance=%+v known=%v", activeState, known)
	absentState, known, err := reopened.UpstreamState("bucket", "absent")
	bloodMust(t, err, "absent provenance")
	bloodCheck(t, known && absentState.Absent && absentState.ETag == "", "absent provenance=%+v known=%v", absentState, known)
	next, err := reopened.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-3", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "next"}, "owner-2", time.Hour)
	bloodMust(t, err, "next fencing prepare")
	bloodCheck(t, next.PreparedToken > prepared.PreparedToken, "fencing token not preserved: prior=%d next=%+v", prepared.PreparedToken, next)
}

type bloodPreparedRecoveryFixture struct {
	dataDir   string
	cacheDir  string
	outPath   string
	meta      storage.ObjectMeta
	live      runthrough.OutboxEntry
	liveOwner string
}

func bloodPreparedRecoverySetup(t *testing.T) bloodPreparedRecoveryFixture {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	localStore, err := blood.NewFilesystemStore(dataDir)
	bloodMust(t, err, "open local store")
	bloodMust(t, localStore.CreateBucket(ctx, "bucket"), "create bucket")
	meta, err := localStore.PutObject(ctx, "bucket", "changed", strings.NewReader("changed"), storage.PutOptions{})
	bloodMust(t, err, "put changed")
	unchanged, err := localStore.PutObject(ctx, "bucket", "unchanged", strings.NewReader("unchanged"), storage.PutOptions{})
	bloodMust(t, err, "put unchanged")
	bloodMust(t, localStore.Close(), "close local store")
	cacheDir := t.TempDir()
	outPath := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(outPath)
	bloodMust(t, err, "open outbox")
	_, err = out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "changed", PreviousVersion: "previous-version", UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond)
	bloodMust(t, err, "prepare changed")
	_, err = out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-2", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "missing", PreviousVersion: "previous-version", UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond)
	bloodMust(t, err, "prepare missing")
	_, err = out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-3", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "unchanged", PreviousVersion: unchanged.VersionID, UpstreamAbsent: true}, "stow-999999-dead", time.Nanosecond)
	bloodMust(t, err, "prepare unchanged")
	liveOwner := "stow-" + strconv.Itoa(os.Getpid()) + "-prepared"
	live, err := out.PrepareOwned(runthrough.OutboxEntry{ID: "outbox-4", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "live-key", UpstreamAbsent: true}, liveOwner, time.Nanosecond)
	bloodMust(t, err, "prepare live")
	bloodMust(t, out.Close(), "close outbox")
	return bloodPreparedRecoveryFixture{dataDir: dataDir, cacheDir: cacheDir, outPath: outPath, meta: *meta, live: live, liveOwner: liveOwner}
}

func TestBloodOutboxRecoversGoOriginPreparedIntents(t *testing.T) {
	fixture := bloodPreparedRecoverySetup(t)
	fields, _ := startTestBlood(t, []string{
		"STOW_ENDPOINT=http://127.0.0.1:1", "STOW_ACCESS_KEY_ID=AK", "STOW_SECRET_ACCESS_KEY=SK",
	}, "serve", "--port", "0", "--data-dir", fixture.dataDir, "--cache-dir", fixture.cacheDir, "--mode", "run-through", "--offline", "--admin-token", "admin-secret")
	pendingCount, entries, preparedEntries := bloodInspectOutbox(t, fields["endpoint"])
	bloodCheck(t, pendingCount == 1, "pending after recovery=%d", pendingCount)
	bloodCheck(t, len(entries) == 1 && entries[0]["id"] == "outbox-1", "entries after recovery=%v", entries)
	bloodCheck(t, len(preparedEntries) == 1 && preparedEntries[0]["id"] == "outbox-4", "prepared after recovery=%v", preparedEntries)
	reopened, err := runthrough.NewFileOutbox(fixture.outPath)
	bloodMust(t, err, "reopen outbox")
	pending, err := reopened.PendingSnapshot()
	bloodMust(t, err, "pending snapshot")
	bloodCheck(t, len(pending) == 1 && pending[0].ID == "outbox-1", "pending after recovery=%+v", pending)
	bloodCheck(t, pending[0].Version == fixture.meta.VersionID && !pending[0].Prepared && pending[0].PreparedToken == 0 && pending[0].PreparedOwner == "" && pending[0].PreviousVersion == "previous-version", "pending fields=%+v want version=%q", pending[0], fixture.meta.VersionID)
	prepared, err := reopened.PreparedSnapshot()
	bloodMust(t, err, "prepared snapshot")
	bloodCheck(t, len(prepared) == 1 && prepared[0].ID == fixture.live.ID && prepared[0].PreparedOwner == fixture.liveOwner && prepared[0].PreparedToken == fixture.live.PreparedToken, "prepared after recovery=%+v", prepared)
}

func bloodGoLocalStoreObject(t *testing.T, dataDir string) {
	t.Helper()
	ctx := context.Background()
	localStore, err := blood.NewFilesystemStore(dataDir)
	bloodMust(t, err, "open local store")
	bloodMust(t, localStore.CreateBucket(ctx, "bucket"), "create bucket")
	_, err = localStore.PutObject(ctx, "bucket", "key", strings.NewReader("go-local"), storage.PutOptions{ContentType: "text/plain", Metadata: map[string]string{"origin": "go"}})
	bloodMust(t, err, "put local")
	bloodCheckLocalBody(t, localStore, ctx)
	bloodMust(t, localStore.Close(), "close local store")
	reopenedStore, err := blood.NewFilesystemStore(dataDir)
	bloodMust(t, err, "reopen local store")
	bloodCheckLocalBody(t, reopenedStore, ctx)
	_ = reopenedStore.Close()
}

func bloodCheckLocalBody(t *testing.T, localStore storage.Store, ctx context.Context) {
	t.Helper()
	rc, _, err := localStore.GetObject(ctx, "bucket", "key")
	bloodMust(t, err, "local get")
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	bloodCheck(t, string(data) == "go-local", "local store body=%q", data)
}

func TestBloodOutboxRehydratesGoOriginPutPayload(t *testing.T) {
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	_, err := up.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("bucket")})
	bloodMust(t, err, "upstream bucket")
	dataDir := t.TempDir()
	bloodGoLocalStoreObject(t, dataDir)
	cacheDir := t.TempDir()
	outPath := filepath.Join(cacheDir, "outbox.json")
	out, err := runthrough.NewFileOutbox(outPath)
	bloodMust(t, err, "open outbox")
	_, err = out.Enqueue(runthrough.OutboxEntry{ID: "outbox-1", Operation: runthrough.OutboxPut, Bucket: "bucket", Key: "key", UpstreamAbsent: true, CreatedAt: time.Now().UTC()})
	bloodMust(t, err, "enqueue")
	bloodMust(t, out.Close(), "close outbox")
	fields, _ := startTestBlood(t, []string{
		"STOW_ENDPOINT=" + upstreamURL, "STOW_ACCESS_KEY_ID=" + upstreamCreds.AccessKeyID, "STOW_SECRET_ACCESS_KEY=" + upstreamCreds.SecretAccessKey,
	}, "serve", "--port", "0", "--data-dir", dataDir, "--cache-dir", cacheDir, "--mode", "run-through", "--allow-live-writes", "--admin-token", "admin-secret")
	bloodAdminPost(t, fields["endpoint"]+"/_stow/outbox/retry")
	bloodCheck(t, bloodClientBody(t, ctx, up, "bucket", "key") == "go-local", "upstream rehydrated body mismatch")
	reopened, err := runthrough.NewFileOutbox(outPath)
	bloodMust(t, err, "reopen outbox")
	pending, err := reopened.PendingSnapshot()
	bloodMust(t, err, "pending snapshot")
	bloodCheck(t, len(pending) == 0, "outbox pending after retry=%+v", pending)
}
