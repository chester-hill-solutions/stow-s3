package bloodapp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func startBloodMCPHTTP(t *testing.T, extra ...string) string {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	args := append([]string{"mcp", "--object-dir", t.TempDir(), "--bucket", "probe", "--create-bucket", "--http-addr", "127.0.0.1:0"}, extra...)
	return startBloodMCPHTTPProcess(t, binary, args)
}

func startBloodMCPWorkspaceHTTP(t *testing.T, extra ...string) string {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	base := t.TempDir()
	input := filepath.Join(base, "input")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	registry := filepath.Join(base, "registry")
	manifest := filepath.Join(base, "task.json")
	document := map[string]any{
		"version": 1, "root": root, "registry_dir": registry, "bucket": "workspace",
		"inputs": []map[string]any{{"source": filepath.Join(input, "a.txt"), "destination": "a.txt"}},
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, encoded, 0o644); err != nil {
		t.Fatal(err)
	}
	prepared, err := exec.Command(binary, "workspace", "prepare", "--manifest", manifest).CombinedOutput()
	if err != nil {
		t.Fatalf("prepare workspace: %v\n%s", err, prepared)
	}
	var result struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(prepared, &result); err != nil {
		t.Fatalf("prepare output: %v\n%s", err, prepared)
	}
	args := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", result.WorkspaceID, "--timeout", "10s", "--http-addr", "127.0.0.1:0"}, extra...)
	return startBloodMCPHTTPProcess(t, binary, args)
}

func startBloodMCPHTTPProcess(t *testing.T, binary string, args []string) string {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = envWithout("STOW_MCP_TOKEN")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start blood mcp http: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	endpoint := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if line := scanner.Text(); strings.HasPrefix(line, "mcp http listening on ") {
				endpoint <- strings.TrimPrefix(line, "mcp http listening on ")
				return
			}
		}
		close(endpoint)
	}()
	select {
	case reported, ok := <-endpoint:
		if !ok {
			t.Fatal("blood mcp http exited before reporting an endpoint")
		}
		if !strings.HasPrefix(reported, "http://127.0.0.1:") {
			t.Fatalf("endpoint = %q, want loopback", reported)
		}
		return reported
	case <-time.After(10 * time.Second):
		t.Fatal("blood mcp http did not report an endpoint")
		return ""
	}
}

func TestBloodMCPObjectHTTPStreamable(t *testing.T) {
	endpoint := startBloodMCPHTTP(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) < 5 {
		t.Fatalf("list tools: %v, %+v", err, tools)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "stow_object_capabilities"})
	if err != nil || result.IsError {
		t.Fatalf("capabilities: %v %+v", err, result)
	}
	saveArgs := map[string]any{"key": "a.txt", "data_base64": "aGVsbG8=", "request_key": "http-save-1", "replace": true}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "stow_object_save", Arguments: saveArgs})
	if err != nil || result.IsError {
		t.Fatalf("save: %v %+v", err, result)
	}
	readArgs := map[string]any{"key": "a.txt"}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "stow_object_read_for_save", Arguments: readArgs})
	if err != nil || result.IsError {
		t.Fatalf("read: %v %+v", err, result)
	}
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			var out map[string]any
			if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
				t.Fatalf("read result json: %v", err)
			}
			obj, _ := out["object"].(map[string]any)
			if obj == nil || obj["data_base64"] != "aGVsbG8=" {
				t.Fatalf("read data = %v", out)
			}
		}
	}
}

func TestBloodMCPWorkspaceHTTPStreamable(t *testing.T) {
	endpoint := startBloodMCPWorkspaceHTTP(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("list tools: %v, %+v", err, tools)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "stow_workspace_inspect"})
	if err != nil || result.IsError {
		t.Fatalf("inspect: %v %+v", err, result)
	}
}

func TestBloodMCPObjectHTTPBearer(t *testing.T) {
	endpoint := startBloodMCPHTTP(t, "--mcp-token", "s3cret")
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"p","version":"1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized || !strings.Contains(response.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("unauthenticated status=%d challenge=%q", response.StatusCode, response.Header.Get("WWW-Authenticate"))
	}
	request, _ = http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"p","version":"1"}}}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer s3cret")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authenticated status=%d", response.StatusCode)
	}
}

func TestBloodMCPObjectHTTPExposureRefusals(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	cases := []struct {
		name        string
		args        []string
		wantMessage string
	}{
		{"wildcard needs consent", []string{"--http-addr", "0.0.0.0:0"}, "--allow-insecure-remote"},
		{"consent needs token", []string{"--http-addr", "192.0.2.1:0", "--allow-insecure-remote"}, "--mcp-token"},
		{"inline consent needs token", []string{"-http-addr=192.0.2.1:0", "-allow-insecure-remote=true"}, "--mcp-token"},
		{"blank token", []string{"--http-addr", "127.0.0.1:0", "--mcp-token", "   "}, "--mcp-token"},
		{"malformed address", []string{"--http-addr", "not-an-address"}, "invalid --http-addr"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			args := append([]string{"mcp", "--object-dir", t.TempDir(), "--bucket", "probe", "--create-bucket"}, testCase.args...)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Env = envWithout("STOW_MCP_TOKEN")
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("server started on refused address: %s", output)
			}
			if !strings.Contains(string(output), testCase.wantMessage) {
				t.Errorf("refusal = %q, want %s", output, testCase.wantMessage)
			}
			if strings.Contains(string(output), "mcp http listening") {
				t.Errorf("server reported a listener after refusing: %s", output)
			}
		})
	}
}

func postObjectRPC(t *testing.T, endpoint, line string, status int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(line))
	bloodMust(t, err, "prepare MCP request")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	bloodMust(t, err, "send MCP request")
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	bloodMust(t, err, "read MCP reply")
	bloodCheck(t, resp.StatusCode == status && len(out) <= 256<<10, "MCP status %d, %d bytes; want %d within budget", resp.StatusCode, len(out), status)
	if status == http.StatusAccepted {
		bloodCheck(t, len(out) == 0, "notification produced a reply: %.100s", out)
	} else {
		bloodCheck(t, json.Valid(out), "invalid MCP reply: %.100s", out)
	}
	return out
}

func TestBloodMCPObjectHTTPInvalidCall(t *testing.T) {
	endpoint := startBloodMCPHTTP(t)
	const save = `"method":"tools/call","params":{"name":"stow_object_save","arguments":{"key":"k","request_key":"r","data_base64":"YQ==","replace":true}}}`
	postObjectRPC(t, endpoint, `{"jsonrpc":"2.0",`+save, http.StatusAccepted)
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":null,` + save,
		`{"jsonrpc":"2.0","id":1,"\u0069d":2,` + save,
		`{"jsonrpc":"2.0","id":1,"method":"ping",` + save,
		`{"jsonrpc":"2.0","id":1,` + save + `{}`,
		`{"jsonrpc":"2.0","id":"` + strings.Repeat("a", 256<<10) + `",` + save,
	} {
		out := postObjectRPC(t, endpoint, line, http.StatusOK)
		bloodCheck(t, strings.Contains(string(out), `"error":`), "invalid call accepted: %.120s", out)
	}
	out := postObjectRPC(t, endpoint, `{"jsonrpc":"2.0","id":"ok","method":"tools/call","params":{"name":"stow_object_read_for_save","arguments":{"key":"k"}}}`, http.StatusOK)
	bloodCheck(t, strings.Contains(string(out), `"absent":true`), "uncorrelated save mutated store: %.120s", out)
}

func TestBloodMCPObjectHTTPControlCharacters(t *testing.T) {
	endpoint := startBloodMCPHTTP(t)
	const call = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"stow_object_save","arguments":{"key":"k","request_key":"r","data_base64":"YQ==","metadata":{"note":"\b\f\u0001"},"replace":true}}}`
	for _, replay := range []bool{false, true} {
		out := postObjectRPC(t, endpoint, call, http.StatusOK)
		var reply struct {
			Result struct {
				IsError           bool
				StructuredContent struct {
					Outcome  string
					Replayed bool
					Object   struct{ Metadata map[string]string }
				}
			}
		}
		bloodMust(t, json.Unmarshal(out, &reply), "decode saved metadata")
		got := reply.Result.StructuredContent
		bloodCheck(t, !reply.Result.IsError && got.Outcome == "committed" && got.Replayed == replay &&
			got.Object.Metadata["note"] == "\b\f\x01", "changed metadata or receipt: %+v", got)
	}
}

func TestBloodMCPObjectHTTPStoreLifetime(t *testing.T) {
	dir := t.TempDir()
	endpoint := startBloodMCPHTTP(t, "--object-dir", dir)
	path := filepath.Join(dir, "state.json")
	// Simulate an inaccessible snapshot while the server owns this store.
	// Ping must still work. A write must refuse and preserve the previous image.
	bloodMust(t, os.Rename(path, path+".saved"), "hide snapshot")
	ping := postObjectRPC(t, endpoint, `{"jsonrpc":"2.0","id":17,"method":"ping"}`, http.StatusOK)
	bloodCheck(t, strings.Contains(string(ping), `"id":17`), "ping lost its id: %.120s", ping)
	const save = `{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"stow_object_save","arguments":{"key":"k","request_key":"r","data_base64":"YQ==","replace":true}}}`
	out := postObjectRPC(t, endpoint, save, http.StatusOK)
	bloodCheck(t, strings.Contains(string(out), `"isError":true`) && !strings.Contains(string(out), `"outcome":"committed"`), "false commit: %.120s", out)
	_, err := os.Lstat(path)
	bloodCheck(t, os.IsNotExist(err), "snapshot recreated: %v", err)
	bloodMust(t, os.Rename(path+".saved", path), "restore snapshot")
	retry := postObjectRPC(t, endpoint, save, http.StatusOK)
	bloodCheck(t, strings.Contains(string(retry), `"outcome":"committed"`) && strings.Contains(string(retry), `"replayed":false`), "retry failed: %.140s", retry)
}
