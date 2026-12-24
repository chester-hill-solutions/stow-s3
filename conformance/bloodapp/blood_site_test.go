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

func bloodSiteFixture(t *testing.T) string {
	t.Helper()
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
	return root
}

func bloodSiteRequest(t *testing.T, client *http.Client, method, url, accept string) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return response, string(body)
}

func bloodSiteExpectStatus(t *testing.T, response *http.Response, want int) {
	t.Helper()
	if response.StatusCode != want {
		t.Fatalf("status=%d, want %d", response.StatusCode, want)
	}
}

func bloodSiteExpectBody(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("body=%q, want %q", got, want)
	}
}

func bloodSiteExpectHeader(t *testing.T, response *http.Response, name, want string) {
	t.Helper()
	if got := response.Header.Get(name); got != want {
		t.Fatalf("%s = %q, want %q", name, got, want)
	}
}

func bloodSiteExpectNoHeader(t *testing.T, response *http.Response, name string) {
	t.Helper()
	if got := response.Header.Get(name); got != "" {
		t.Fatalf("%s = %q, want absent", name, got)
	}
}

func bloodSiteCheckRefused(t *testing.T, client *http.Client, endpoint, target string) {
	t.Helper()
	response, body := bloodSiteRequest(t, client, http.MethodGet, endpoint+target, "")
	if response.StatusCode == http.StatusOK || strings.Contains(body, "do not serve") {
		t.Fatalf("%s leaked status=%d body=%q", target, response.StatusCode, body)
	}
}

func TestBloodSiteServesStaticBuildAndNegotiatesMarkdown(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	root := bloodSiteFixture(t)
	endpoint := startBloodSite(t, binary, root)
	client := &http.Client{Timeout: 10 * time.Second}
	noRedirect := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	response, body := bloodSiteRequest(t, client, http.MethodGet, endpoint+"/", "")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "<h1>home</h1>")
	bloodSiteExpectHeader(t, response, "Content-Type", "text/html; charset=utf-8")
	bloodSiteExpectHeader(t, response, "Cache-Control", "no-cache")
	bloodSiteExpectHeader(t, response, "X-Content-Type-Options", "nosniff")
	bloodSiteExpectHeader(t, response, "Referrer-Policy", "strict-origin-when-cross-origin")
	bloodSiteExpectHeader(t, response, "Vary", "Accept")

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/", "text/markdown")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "# agent\n")
	bloodSiteExpectHeader(t, response, "Content-Type", "text/markdown; charset=utf-8")
	bloodSiteExpectHeader(t, response, "Cache-Control", "public, max-age=3600")
	bloodSiteExpectHeader(t, response, "Vary", "Accept")

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/", "text/markdown;q=0.9, text/html;q=0.5")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "# agent\n")

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/", "text/html, text/markdown;q=0.5")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "<h1>home</h1>")

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/assets/app.js", "")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "console.log(1);")
	bloodSiteExpectHeader(t, response, "Content-Type", "text/javascript; charset=utf-8")
	bloodSiteExpectHeader(t, response, "Cache-Control", "public, max-age=3600")
	bloodSiteExpectNoHeader(t, response, "Vary")

	response, body = bloodSiteRequest(t, client, http.MethodHead, endpoint+"/assets/logo.svg", "")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "")
	bloodSiteExpectHeader(t, response, "Content-Type", "image/svg+xml")
	bloodSiteExpectHeader(t, response, "Content-Length", strconv.Itoa(len("<svg/>")))

	response, body = bloodSiteRequest(t, noRedirect, http.MethodGet, endpoint+"/docs/guide?ref=nav", "")
	bloodSiteExpectStatus(t, response, http.StatusMovedPermanently)
	bloodSiteExpectHeader(t, response, "Location", "/docs/guide/?ref=nav")
	_ = body

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/docs/guide/", "")
	bloodSiteExpectStatus(t, response, http.StatusOK)
	bloodSiteExpectBody(t, body, "<h1>guide</h1>")

	response, body = bloodSiteRequest(t, client, http.MethodGet, endpoint+"/missing", "")
	bloodSiteExpectStatus(t, response, http.StatusNotFound)
	_ = body

	for _, target := range []string{"/%2e%2e/secret.txt", "/..%2fsecret.txt", "/assets%5capp.js"} {
		bloodSiteCheckRefused(t, client, endpoint, target)
	}

	response, body = bloodSiteRequest(t, client, http.MethodPost, endpoint+"/", "")
	bloodSiteExpectStatus(t, response, http.StatusMethodNotAllowed)
	_ = body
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
