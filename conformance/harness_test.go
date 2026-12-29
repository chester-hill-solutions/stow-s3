package conformance_test

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/chester-hill-solutions/stow-s3/conformance/corpus"
	"github.com/chester-hill-solutions/stow-s3/internal/adapterbridge"
	"github.com/chester-hill-solutions/stow-s3/internal/auth"
	"github.com/chester-hill-solutions/stow-s3/internal/runtime"
	"github.com/chester-hill-solutions/stow-s3/internal/s3api"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow/persistence/directory"
)

const testRegion = auth.DefaultRegion

// testEnv hosts a local stow s3api.Server with SigV4 auth and an AWS SDK v2 client.
type testEnv struct {
	t        *testing.T
	Server   *s3api.Server
	Creds    auth.Credentials
	Client   *s3.Client
	Presign  *s3.PresignClient
	Endpoint string
	Status   *responseStatusCapture
}

type responseStatusCapture struct {
	mu     sync.Mutex
	status int
}

func (c *responseStatusCapture) capture(stack *middleware.Stack) error {
	return stack.Deserialize.Add(middleware.DeserializeMiddlewareFunc("conformance-status", func(ctx context.Context, in middleware.DeserializeInput, next middleware.DeserializeHandler) (middleware.DeserializeOutput, middleware.Metadata, error) {
		out, metadata, err := next.HandleDeserialize(ctx, in)
		if err == nil {
			if response, ok := out.RawResponse.(*smithyhttp.Response); ok && response.Response != nil {
				c.mu.Lock()
				c.status = response.StatusCode
				c.mu.Unlock()
			}
		}
		return out, metadata, err
	}), middleware.After)
}

func (c *responseStatusCapture) StatusCode() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func newConformanceStore(t *testing.T) storage.Store {
	t.Helper()
	switch os.Getenv("STOW_CONFORMANCE_BACKEND") {
	case "", "memory":
		return storage.NewMemoryStore()
	case "filesystem":
		store, err := fs.NewFilesystemStore(t.TempDir())
		if err != nil {
			t.Fatalf("filesystem store: %v", err)
		}
		return store
	case "blood":
		store, err := blood.NewFilesystemStore(t.TempDir())
		if err != nil {
			t.Fatalf("blood filesystem store: %v", err)
		}
		return store
	case "blood-memory":
		store, err := blood.NewMemoryStore()
		if err != nil {
			t.Fatalf("blood memory store: %v", err)
		}
		return store
	case "runtime":
		return newRuntimeConformanceStore(t)
	case "adapter":
		backend, err := directory.Open(t.TempDir())
		if err != nil {
			t.Fatalf("directory adapter: %v", err)
		}
		store, err := adapterbridge.Bind(backend)
		if err != nil {
			t.Fatalf("adapter bridge: %v", err)
		}
		return store
	default:
		t.Fatalf("unknown STOW_CONFORMANCE_BACKEND %q", os.Getenv("STOW_CONFORMANCE_BACKEND"))
		return nil
	}
}

func newRuntimeConformanceStore(t *testing.T) storage.Store {
	t.Helper()
	backing := storage.Store(storage.NewMemoryStore())
	runtimeBackend := runtime.BackendMemory
	if os.Getenv("STOW_CONFORMANCE_RUNTIME_BACKEND") == "filesystem" {
		store, err := fs.NewFilesystemStore(t.TempDir())
		if err != nil {
			t.Fatalf("runtime filesystem store: %v", err)
		}
		backing = store
		runtimeBackend = runtime.BackendFilesystem
	} else if os.Getenv("STOW_CONFORMANCE_RUNTIME_BACKEND") == "blood" {
		store, err := blood.NewFilesystemStore(t.TempDir())
		if err != nil {
			t.Fatalf("runtime blood store: %v", err)
		}
		backing = store
		runtimeBackend = runtime.BackendBlood
	}
	instance, err := runtime.OpenWithStore(runtime.Options{
		Backend:    runtimeBackend,
		MaxBytes:   int64(^uint64(0) >> 1),
		MaxObjects: int64(^uint64(0) >> 1),
	}, backing, nil)
	if err != nil {
		t.Fatalf("runtime instance: %v", err)
	}
	store, err := runtime.NewStoreAdapter(instance)
	if err != nil {
		t.Fatalf("runtime adapter: %v", err)
	}
	return store
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	if os.Getenv("STOW_CONFORMANCE_EXTERNAL") == "blood" {
		return newBloodAppTestEnv(t)
	}

	creds := auth.Credentials{
		AccessKeyID:     "AKIACONFORMANCETEST01",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}

	store := newConformanceStore(t)
	verifier := auth.NewVerifier(testRegion)
	srv, err := s3api.New(s3api.Config{
		Store:  store,
		Auth:   s3api.SigV4Auth(verifier, creds),
		Host:   "127.0.0.1",
		Port:   0,
		Region: testRegion,
	})
	if err != nil {
		t.Fatalf("s3api.New: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for srv.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.Addr() == "" {
		t.Fatal("server failed to bind")
	}

	endpoint := "http://" + srv.Addr()
	status := &responseStatusCapture{}
	client := newS3Client(t, endpoint, creds, status)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		select {
		case err := <-errCh:
			if err != nil && err != http.ErrServerClosed {
				t.Logf("server exit: %v", err)
			}
		case <-time.After(2 * time.Second):
		}
		if err := store.Close(); err != nil {
			t.Logf("store close: %v", err)
		}
	})

	return &testEnv{
		t:        t,
		Server:   srv,
		Creds:    creds,
		Client:   client,
		Presign:  s3.NewPresignClient(client),
		Endpoint: endpoint,
		Status:   status,
	}
}

func parseBloodReadyLine(line string) (string, string, string) {
	var endpoint, accessKey, secretKey string
	for _, field := range strings.Fields(line) {
		switch {
		case strings.HasPrefix(field, "endpoint="):
			endpoint = strings.TrimPrefix(field, "endpoint=")
		case strings.HasPrefix(field, "access_key="):
			accessKey = strings.TrimPrefix(field, "access_key=")
		case strings.HasPrefix(field, "secret_key="):
			secretKey = strings.TrimPrefix(field, "secret_key=")
		}
	}
	return endpoint, accessKey, secretKey
}

func waitBloodReady(t *testing.T, cmd *exec.Cmd, stdout interface{ Read([]byte) (int, error) }) string {
	t.Helper()
	readyCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "STOW_READY ") {
				select {
				case readyCh <- line:
				default:
				}
			}
		}
	}()
	select {
	case line := <-readyCh:
		return line
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("blood app did not print STOW_READY")
		return ""
	}
}

func newBloodAppTestEnv(t *testing.T) *testEnv {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		binary = "../bin/stow-blood"
	}
	return startBloodApp(t, exec.Command(binary, "--port", "0", "--data-dir", t.TempDir()))
}

func startBloodApp(t *testing.T, cmd *exec.Cmd) *testEnv {
	t.Helper()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("blood app stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start blood app: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	endpoint, accessKey, secretKey := parseBloodReadyLine(waitBloodReady(t, cmd, stdout))
	if endpoint == "" || accessKey == "" || secretKey == "" {
		t.Fatal("incomplete Blood ready line")
	}
	creds := auth.Credentials{AccessKeyID: accessKey, SecretAccessKey: secretKey}
	status := &responseStatusCapture{}
	client := newS3Client(t, endpoint, creds, status)
	return &testEnv{
		t:        t,
		Client:   client,
		Presign:  s3.NewPresignClient(client),
		Endpoint: endpoint,
		Creds:    creds,
		Status:   status,
	}
}

func newS3Client(t *testing.T, endpoint string, creds auth.Credentials, status *responseStatusCapture) *s3.Client {
	t.Helper()

	cfg := aws.Config{
		Region: testRegion,
		Credentials: credentials.NewStaticCredentialsProvider(
			creds.AccessKeyID,
			creds.SecretAccessKey,
			"",
		),
	}

	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
		o.APIOptions = append(o.APIOptions, status.capture)
	})
}

func uniqueBucket(t *testing.T, parts ...string) string { return corpus.UniqueBucket(t, parts...) }

func createBucket(ctx context.Context, t *testing.T, client *s3.Client, bucket string) {
	corpus.CreateBucket(ctx, t, client, bucket)
}
