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
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"time"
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
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("signal: %v", err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("serve exited with %v", err)
				}
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0 {
					t.Fatalf("exit state = %v", cmd.ProcessState)
				}
			case <-time.After(8 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("serve did not exit on signal")
			}
		})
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
	bloodClientPut(t, ctx, client, "key", "local")
	if !failed.Load() {
		t.Fatal("upstream proxy did not see the first put")
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		got, err := up.GetObject(ctx, &s3.GetObjectInput{Bucket: awsString("bucket"), Key: awsString("key")})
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
	if err := json.Unmarshal(bytesTrimSpace(output), &decoded); err != nil {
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

func bytesTrimSpace(data []byte) []byte {
	return []byte(strings.TrimSpace(string(data)))
}

func awsString(value string) *string {
	return &value
}
