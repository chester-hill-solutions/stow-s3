package bloodapp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func bloodSelfSignedCert(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  nil,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestBloodServeGracefulSignalShutdown(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	certPath, keyPath := bloodSelfSignedCert(t)
	cases := []struct {
		name string
		args []string
		sig  syscall.Signal
	}{
		{name: "plain-sigterm", args: []string{"serve", "--port", "0", "--data-dir", t.TempDir()}, sig: syscall.SIGTERM},
		{name: "plain-sigint", args: []string{"serve", "--port", "0", "--data-dir", t.TempDir()}, sig: syscall.SIGINT},
		{name: "tls-sigterm", args: []string{"serve", "--port", "0", "--data-dir", t.TempDir(), "--tls-cert", certPath, "--tls-key", keyPath}, sig: syscall.SIGTERM},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields, cmd := startTestBlood(t, nil, tc.args...)
			if fields["endpoint"] == "" {
				t.Fatalf("missing endpoint: %+v", fields)
			}
			bloodSignalShutdown(t, cmd, tc.sig)
		})
	}
}

func TestBloodWorkspaceServeLegacyFlagsAndSignalShutdown(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ready, cmd := startBloodWorkspaceServeArgs(t, binary, "-id", fixture.workspace, "-registry-dir", fixture.registry, "-max-bytes", "6")
	caps, _ := ready["capabilities"].(map[string]any)
	bloodCheck(t, caps["max_bytes"] == float64(6), "ready capabilities=%v", caps)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
}

func bloodSignalShutdown(t *testing.T, cmd *exec.Cmd, sig syscall.Signal) {
	t.Helper()
	bloodMust(t, cmd.Process.Signal(sig), "signal")
	bloodWaitForShutdown(t, cmd)
}

func bloodWaitForShutdown(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		bloodMust(t, err, "serve shutdown")
		bloodCheck(t, cmd.ProcessState.Success(), "exit state = %v", cmd.ProcessState)
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("serve did not exit on signal")
	}
}

func TestBloodServeAutomaticOutboxRetry(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	upstreamURL, upstreamCreds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, upstreamCreds.AccessKeyID, upstreamCreds.SecretAccessKey)
	ctx := context.Background()
	bloodClientCreateBucket(t, ctx, up, "bucket")

	var failed atomic.Bool
	target, err := url.Parse(upstreamURL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	upstreamProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && failed.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("<Error><Code>ServiceUnavailable</Code><Message>try again</Message></Error>"))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(upstreamProxy.Close)

	env := []string{
		"STOW_ENDPOINT=" + upstreamProxy.URL,
		"STOW_ACCESS_KEY_ID=" + upstreamCreds.AccessKeyID,
		"STOW_SECRET_ACCESS_KEY=" + upstreamCreds.SecretAccessKey,
	}
	fields, _ := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", t.TempDir(), "--allow-live-writes")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	bloodClientCreateBucket(t, ctx, client, "bucket")
	bloodCheckCommittedFailure(t, fields)
	if !failed.Load() {
		t.Fatal("upstream proxy did not see the first put")
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		got, err := up.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key")})
		if err == nil {
			body, _ := io.ReadAll(got.Body)
			_ = got.Body.Close()
			if string(body) != "local" {
				t.Fatalf("upstream body=%q", body)
			}
			break
		}
		if time.Now().After(deadline) {
			raw, _ := http.Get(fields["endpoint"] + "/_stow/inspect")
			inspectBody := []byte{}
			if raw != nil {
				inspectBody, _ = io.ReadAll(raw.Body)
				_ = raw.Body.Close()
			}
			t.Fatalf("automatic retry did not reach upstream: %v inspect=%s", err, inspectBody)
		}
		time.Sleep(100 * time.Millisecond)
	}
	bloodInspectOutboxDrained(t, fields["endpoint"])
}

func TestBloodServeSingleDashFlagCompatibility(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fields, _ := startTestBlood(t, nil, "serve", "-port", "0", "-data-dir", t.TempDir(), "-region", "us-east-1")
	if fields["endpoint"] == "" {
		t.Fatalf("single-dash serve flags not accepted: %+v", fields)
	}
	output, err := exec.Command(binary, "doctor", "-json").CombinedOutput()
	if err != nil {
		t.Fatalf("doctor -json: %v\n%s", err, output)
	}
	var decoded map[string]any
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatalf("doctor -json not json: %v\n%s", err, output)
	}
}

func TestBloodLegacySingleDashFlagsAndHelpDrift(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	listOut, err := exec.Command(binary, "workspace", "list", "-registry-dir", fixture.registry).CombinedOutput()
	if err != nil || !strings.Contains(string(listOut), fixture.workspace) {
		t.Fatalf("workspace list single-dash: err=%v out=%s", err, listOut)
	}
	commandCases := []struct {
		args     []string
		wantFail bool
	}{
		{args: []string{"mcp", "-help"}},
		{args: []string{"prewarm", "-help"}},
		{args: []string{"workspace", "serve", "-id", fixture.workspace, "-registry-dir", fixture.registry, "-bogus"}, wantFail: true},
		{args: []string{"serve", "-bogus"}, wantFail: true},
	}
	for _, tc := range commandCases {
		output, runErr := exec.Command(binary, tc.args...).CombinedOutput()
		if tc.wantFail && runErr == nil {
			t.Fatalf("args=%v expected failure, output=%s", tc.args, output)
		}
		if !tc.wantFail && runErr != nil {
			t.Fatalf("args=%v err=%v output=%s", tc.args, runErr, output)
		}
	}
	helpCases := []struct {
		args []string
		want []string
	}{
		{[]string{"workspace", "checkpoint", "--help"}, []string{"--portable", "--timeout"}},
		{[]string{"mcp", "--help"}, []string{"--max-files"}},
		{[]string{"workspace", "serve", "--help"}, []string{"--max-bytes", "--max-objects"}},
	}
	for _, tc := range helpCases {
		output, err := exec.Command(binary, tc.args...).CombinedOutput()
		if err != nil {
			t.Fatalf("help %v: %v\n%s", tc.args, err, output)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(output), want) {
				t.Fatalf("help %v missing %q: %s", tc.args, want, output)
			}
		}
	}
}

func TestBloodWorkspaceCommandsRejectUnknownFlags(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, args := range [][]string{
		{"workspace", "prepare", "--bogus"},
		{"workspace", "list", "--bogus"},
		{"workspace", "resume", "--bogus"},
		{"workspace", "checkpoint", "--bogus"},
		{"workspace", "preview", "--bogus"},
		{"workspace", "restore", "--bogus"},
		{"workspace", "diff", "--bogus"},
		{"workspace", "export", "--bogus"},
		{"workspace", "import", "--bogus"},
		{"workspace", "handoff", "--bogus"},
		{"workspace", "adopt", "--bogus"},
		{"workspace", "delta", "--bogus"},
		{"workspace", "apply", "--bogus"},
		{"workspace", "collect", "--bogus"},
		{"workspace", "prune", "--bogus"},
		{"workspace", "destroy", "--bogus"},
	} {
		output, err := exec.Command(binary, args...).CombinedOutput()
		if err == nil || !strings.Contains(string(output), "flag provided but not defined: --bogus") {
			t.Fatalf("args=%v expected unknown-flag rejection, err=%v output=%s", args, err, output)
		}
	}
}

func TestBloodWorkspaceFlagValidationAndHelp(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	for _, verb := range []string{"list", "collect", "prune"} {
		out, err := runBloodWorkspaceCLI(t, "workspace", verb, "-registry-dir", fixture.registry, "-help")
		bloodMust(t, err, "help for "+verb)
		if !strings.Contains(out, "--registry-dir") || strings.Contains(out, "--include-adopted") != (verb == "prune") {
			t.Fatalf("workspace %s help: %s", verb, out)
		}
	}
	out, err := runBloodWorkspaceCLI(t, "workspace", "list", "--registry-dir", t.TempDir(), "-registry-dir="+fixture.registry)
	bloodMust(t, err, "repeated registry flag")
	bloodCheck(t, strings.Contains(out, fixture.workspace), "last registry flag did not win")
	for _, tc := range [][]string{
		{"list", "--registry-dir"},
		{"list", "--include-adopted"},
		{"list", "--team=dev", "--version"},
		{"prune", "--include-adopted=typo", "--registry-dir", fixture.registry},
		{"checkpoint", "-id", fixture.workspace, "-registry-dir", fixture.registry, "-max-files", "NaN"},
		{"checkpoint", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--timeout", "later"},
		{"checkpoint", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--timeout=18446744073709551615ns"},
	} {
		_, err := runBloodWorkspaceCLI(t, append([]string{"workspace"}, tc...)...)
		if err == nil {
			t.Errorf("accepted workspace %v", tc)
		}
	}
	for _, flag := range []string{"--max-concurrent-requests=no", "--max-request-bytes=", "--max-bytes=invalid", "--ready-fd=x", "--parent-pid=9999999999999999"} {
		bloodRefuseWorkspaceServe(t, binary, fixture, "invalid", flag)
	}
	// A help flag after valid options must never execute the verb.
	out, err = runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--help")
	bloodMust(t, err, "destroy help")
	_, statErr := os.Stat(filepath.Join(fixture.root, "seed.txt"))
	bloodCheck(t, statErr == nil && strings.Contains(out, "--id"), "destroy --help ran the operation: %v", statErr)
}

func TestBloodServeInlineFlags(t *testing.T) {
	const origin = "https://app.example.test"
	fields, _ := startTestBlood(t, nil, "serve", "-port=0", "-memory", "-max-concurrent-requests=3",
		"-access-key", "-keep-this=value", "-secret-key=a=b=c", "--cors-origin="+origin, "--cors-origin=https://second.example.test")
	bloodCheck(t, fields["access_key"] == "-keep-this=value" && fields["secret_key"] == "a=b=c", "changed flag values")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, fields["endpoint"]+"/probe", nil)
	bloodMust(t, err, "build preflight")
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	resp, err := http.DefaultClient.Do(req)
	bloodMust(t, err, "preflight")
	defer resp.Body.Close()
	bloodCheck(t, resp.Header.Get("Access-Control-Allow-Origin") == origin, "inline CORS allowlist: status=%d headers=%v", resp.StatusCode, resp.Header)
}

func TestBloodServeRefusesInvalidFlags(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, flag := range []string{"--port=65536", "-port=-1", "--port=oops", "--ready-fd=invalid",
		"--parent-pid=999999999999", "--read-only=typo", "--offline=", "--cache-ttl=9223372036854775807h",
		"--max-concurrent-requests=0", "--allow-insecure-remote=nah", "--cors-origin="} {
		cmd := exec.Command(binary, "serve", flag, "--help")
		cmd.Env = envWithout("STOW_")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), strings.Split(flag, "=")[0]) {
			t.Errorf("%s: expected rejection, got err=%v: %.100s", flag, err, out)
		}
	}
}

func TestBloodServeFailedWriteClearsPreparedOutbox(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	upstreamURL, creds := startTestUpstream(t)
	up := s3TestClient(upstreamURL, creds.AccessKeyID, creds.SecretAccessKey)
	bloodClientCreateBucket(t, t.Context(), up, "bucket")
	env := []string{"STOW_ENDPOINT=" + upstreamURL, "STOW_ACCESS_KEY_ID=" + creds.AccessKeyID, "STOW_SECRET_ACCESS_KEY=" + creds.SecretAccessKey}
	ready, _ := startTestBlood(t, env, "serve", "--port", "0", "--data-dir", t.TempDir(), "--mode", "run-through", "--cache-dir", t.TempDir(), "--allow-live-writes", "--max-bytes", "1")
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	bloodClientCreateBucket(t, t.Context(), client, "bucket")
	_, err := client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: aws.String("bucket"), Key: aws.String("key"), Body: strings.NewReader("over")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "rejected local write: %v", err)
	pending, entries, prepared := bloodInspectOutbox(t, ready["endpoint"])
	bloodCheck(t, pending == 0 && len(entries) == 0 && len(prepared) == 0, "rejected write left outbox state: %v %v", entries, prepared)
}

func TestBloodServeRunThroughWritePolicy(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	t.Run("requires durable storage", func(t *testing.T) {
		bloodRefuseServe(t, binary, "require the filesystem backend", "serve", "--port=0", "--mode=run-through", "--memory", "--allow-live-writes")
	})
	upstreamURL, _ := startTestUpstream(t)
	env := append(bloodRunThroughEnv(upstreamURL), "STOW_MODE=run-through", "STOW_POLICY=mirrorWrites", "STOW_ALLOW_LIVE_WRITES=true")
	for _, tc := range []struct {
		name, mode, policy string
		flags              []string
	}{
		{"auto", "run-through", "mirrorWrites", []string{"--mode=auto"}},
		{"no consent", "run-through", "mirrorWrites-disabled", []string{"--allow-live-writes=false", "--memory"}},
		{"read-only", "run-through", "mirrorWrites-disabled", []string{"--read-only"}},
		{"local", "local", "local-only", []string{"--mode=local", "--memory"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"serve", "--port=0", "--data-dir", t.TempDir()}, tc.flags...)
			ready, _ := startTestBlood(t, env, args...)
			var status struct {
				WritePolicy string `json:"write_policy"`
			}
			bloodMust(t, json.Unmarshal(bloodHTTPGet(t, ready["endpoint"]+"/_stow/status"), &status), "status")
			bloodCheck(t, ready["mode"] == tc.mode && status.WritePolicy == tc.policy,
				"got mode=%s policy=%s, want %s %s", ready["mode"], status.WritePolicy, tc.mode, tc.policy)
		})
	}
}

func TestBloodServeLocalWritesStayOffUpstream(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()
	for _, setting := range []string{"STOW_OFFLINE=true", "STOW_BUCKET=elsewhere"} {
		t.Run(setting, func(t *testing.T) {
			env := append(bloodRunThroughEnv(upstream.URL), setting)
			ready, _ := startTestBlood(t, env, "serve", "--port=0", "--data-dir", t.TempDir(), "--mode=run-through", "--allow-live-writes")
			client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			bloodClientPut(t, t.Context(), client, "key", "local")
			pending, entries, prepared := bloodInspectOutbox(t, ready["endpoint"])
			bloodCheck(t, calls.Swap(0) == 0, "local write reached the upstream")
			bloodCheck(t, pending == 0 && len(entries) == 0 && len(prepared) == 0, "local write queued for propagation: %v %v", entries, prepared)
		})
	}
}

func bloodCheckListenAddress(t *testing.T, endpoint, want string) {
	t.Helper()
	u, err := url.Parse(endpoint)
	bloodMust(t, err, "parse readiness endpoint")
	bloodCheck(t, u.Scheme == "http" && u.Hostname() == want && u.Port() != "" && u.Port() != "0", "ready %q, want %s with a bound port", endpoint, want)
	var status struct{ Listen string }
	bloodMust(t, json.Unmarshal(bloodHTTPGet(t, endpoint+"/_stow/status"), &status), "read status at advertised endpoint")
	bloodCheck(t, status.Listen == u.Host, "status at %s reported %s", endpoint, status.Listen)
}

func TestBloodServeReadinessLimits(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	read, write, err := os.Pipe()
	bloodMust(t, err, "create readiness pipe")
	defer read.Close()
	defer write.Close()
	args := []string{"--max-concurrent-requests=3", "--max-request-bytes=123"}
	host, want := "localhost", "127.0.0.1"
	// Linux assigns the full loopback range; macOS typically assigns only .1.
	if runtime.GOOS == "linux" {
		host, want = "127.0.0.2", "127.0.0.2"
	}
	base := []string{"serve", "--memory", "--port=0", "--host", host}
	legacy, child := startTestBlood(t, nil, base...)
	bloodCheckListenAddress(t, legacy["endpoint"], want)
	bloodSignalShutdown(t, child, syscall.SIGTERM)
	base = append(base, "--ready-fd=3")
	cmd := exec.Command(binary, append(base, args...)...)
	cmd.ExtraFiles = []*os.File{write}
	cmd.Env = envWithout("STOW_")
	bloodMust(t, cmd.Start(), "start native server")
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	bloodMust(t, write.Close(), "close parent writer")
	bloodMust(t, read.SetReadDeadline(time.Now().Add(8*time.Second)), "readiness deadline")
	var ready struct {
		ProtocolVersion int    `json:"protocolVersion"`
		Endpoint        string `json:"endpoint"`
		Capabilities    struct {
			Concurrent int `json:"maxConcurrentRequests"`
			Request    int `json:"maxRequestBytes"`
			Uploads    int `json:"maxMultipartUploads"`
		} `json:"capabilities"`
	}
	bloodMust(t, json.NewDecoder(read).Decode(&ready), "read native readiness")
	bloodCheckListenAddress(t, ready.Endpoint, want)
	caps := ready.Capabilities
	bloodCheck(t, ready.ProtocolVersion == 1 && caps.Concurrent == 3 && caps.Request == 123 && caps.Uploads == 1024, "native readiness: %+v", ready)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	workspace, _ := startBloodWorkspaceServe(t, binary, prepareBloodWorkspaceServe(t, binary), args...)
	for name, want := range map[string]float64{"max_concurrent_requests": 3, "max_request_bytes": 123, "max_multipart_uploads": 1024} {
		bloodCheck(t, workspace[name] == want, "workspace %s = %v, want %v", name, workspace[name], want)
	}
}
