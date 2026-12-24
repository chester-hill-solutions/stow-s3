package bloodapp

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startBloodSite(t *testing.T, binary string, dir string) string {
	t.Helper()
	cmd := exec.Command(binary, "site", "serve", "--dir", dir, "--host", "127.0.0.1", "--port", "0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start blood site: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	endpoint := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if line := scanner.Text(); strings.HasPrefix(line, "site listening on ") {
				endpoint <- strings.TrimPrefix(line, "site listening on ")
				return
			}
		}
		close(endpoint)
	}()
	select {
	case reported, ok := <-endpoint:
		if !ok {
			t.Fatal("blood site exited before reporting an endpoint")
		}
		if !strings.HasPrefix(reported, "http://127.0.0.1:") {
			t.Fatalf("endpoint = %q, want loopback", reported)
		}
		return reported
	case <-time.After(10 * time.Second):
		t.Fatal("blood site did not report an endpoint")
		return ""
	}
}

func TestBloodSiteServesStaticBuildAndNegotiatesMarkdown(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	base := t.TempDir()
	root := filepath.Join(base, "site")
	files := map[string]string{
		"index.html":            "<h1>home</h1>",
		"agent.md":              "# agent\n",
		"assets/app.js":         "console.log(1);",
		"assets/logo.svg":       "<svg/>",
		"docs/guide/index.html": "<h1>guide</h1>",
	}
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "secret.txt"), []byte("do not serve"), 0o644); err != nil {
		t.Fatal(err)
	}
	endpoint := startBloodSite(t, binary, root)
	client := &http.Client{Timeout: 10 * time.Second}
	noRedirect := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	get := func(target, accept string) (*http.Response, string) {
		t.Helper()
		request, err := http.NewRequest(http.MethodGet, endpoint+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatalf("read %s: %v", target, err)
		}
		return response, string(body)
	}

	response, body := get("/", "")
	if response.StatusCode != http.StatusOK || body != "<h1>home</h1>" {
		t.Fatalf("root status=%d body=%q", response.StatusCode, body)
	}
	if got := response.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("root content-type = %q", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("root cache-control = %q", got)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
		"Vary":                   "Accept",
	} {
		if got := response.Header.Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}

	response, body = get("/", "text/markdown")
	if response.StatusCode != http.StatusOK || body != "# agent\n" {
		t.Fatalf("markdown status=%d body=%q", response.StatusCode, body)
	}
	if got := response.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Fatalf("markdown content-type = %q", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("markdown cache-control = %q", got)
	}

	response, body = get("/", "text/markdown;q=0.9, text/html;q=0.5")
	if response.StatusCode != http.StatusOK || body != "# agent\n" {
		t.Fatalf("weighted markdown status=%d body=%q", response.StatusCode, body)
	}
	response, body = get("/", "text/html, text/markdown;q=0.5")
	if response.StatusCode != http.StatusOK || body != "<h1>home</h1>" {
		t.Fatalf("html preference status=%d body=%q", response.StatusCode, body)
	}

	response, body = get("/assets/app.js", "")
	if response.StatusCode != http.StatusOK || body != "console.log(1);" {
		t.Fatalf("js status=%d body=%q", response.StatusCode, body)
	}
	if got := response.Header.Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("js content-type = %q", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("js cache-control = %q", got)
	}

	headRequest, err := http.NewRequest(http.MethodHead, endpoint+"/assets/logo.svg", nil)
	if err != nil {
		t.Fatal(err)
	}
	headResponse, err := client.Do(headRequest)
	if err != nil {
		t.Fatalf("HEAD logo: %v", err)
	}
	headBody, _ := io.ReadAll(headResponse.Body)
	_ = headResponse.Body.Close()
	if headResponse.StatusCode != http.StatusOK || len(headBody) != 0 {
		t.Fatalf("head status=%d body=%q", headResponse.StatusCode, headBody)
	}
	if got := headResponse.Header.Get("Content-Type"); got != "image/svg+xml" {
		t.Fatalf("svg content-type = %q", got)
	}
	if got := headResponse.Header.Get("Content-Length"); got != strconv.Itoa(len("<svg/>")) {
		t.Fatalf("svg content-length = %q", got)
	}

	redirectRequest, err := http.NewRequest(http.MethodGet, endpoint+"/docs/guide?ref=nav", nil)
	if err != nil {
		t.Fatal(err)
	}
	redirectResponse, err := noRedirect.Do(redirectRequest)
	if err != nil {
		t.Fatalf("GET redirect: %v", err)
	}
	redirectBody, _ := io.ReadAll(redirectResponse.Body)
	_ = redirectResponse.Body.Close()
	if redirectResponse.StatusCode != http.StatusMovedPermanently || len(redirectBody) == 0 {
		t.Fatalf("redirect status=%d", redirectResponse.StatusCode)
	}
	if got := redirectResponse.Header.Get("Location"); got != "/docs/guide/?ref=nav" {
		t.Fatalf("redirect location = %q", got)
	}
	response, body = get("/docs/guide/", "")
	if response.StatusCode != http.StatusOK || body != "<h1>guide</h1>" {
		t.Fatalf("guide status=%d body=%q", response.StatusCode, body)
	}

	response, body = get("/missing", "")
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("missing status=%d body=%q", response.StatusCode, body)
	}

	for _, target := range []string{"/%2e%2e/secret.txt", "/..%2fsecret.txt", "/assets%5capp.js"} {
		response, body = get(target, "")
		if response.StatusCode == http.StatusOK || strings.Contains(body, "do not serve") {
			t.Fatalf("%s leaked status=%d body=%q", target, response.StatusCode, body)
		}
	}

	postRequest, err := http.NewRequest(http.MethodPost, endpoint+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	postResponse, err := client.Do(postRequest)
	if err != nil {
		t.Fatalf("POST /: %v", err)
	}
	_ = postResponse.Body.Close()
	if postResponse.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d", postResponse.StatusCode)
	}
}

func TestBloodSiteRejectsMissingDirectoryAndPrintsHelp(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	help, err := exec.Command(binary, "site", "-h").CombinedOutput()
	if err != nil || !strings.Contains(string(help), "usage: stow-s3 site serve") || !strings.Contains(string(help), "--dir") {
		t.Fatalf("site help err=%v output=%q", err, help)
	}
	missing, err := exec.Command(binary, "site", "serve", "--dir", filepath.Join(t.TempDir(), "missing")).CombinedOutput()
	if err == nil {
		t.Fatal("site serve accepted a missing directory")
	}
	if !strings.Contains(string(missing), "no such directory") {
		t.Fatalf("missing dir output=%q", missing)
	}
}
