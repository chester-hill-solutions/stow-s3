package bloodapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func prepareBloodWorkspaceFiles(t *testing.T, files map[string]string) (registry, wid string) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	base := t.TempDir()
	source := filepath.Join(base, "source")
	root := filepath.Join(base, "work")
	registry = filepath.Join(base, "registry")
	destinations := make([]string, 0, len(files))
	for destination := range files {
		destinations = append(destinations, destination)
	}
	sort.Strings(destinations)
	inputs := make([]map[string]any, 0, len(destinations))
	for _, destination := range destinations {
		sourcePath := filepath.Join(source, destination)
		if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sourcePath, []byte(files[destination]), 0o644); err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, map[string]any{"source": sourcePath, "destination": destination})
	}
	manifest := filepath.Join(base, "task.json")
	document := map[string]any{"version": 1, "root": root, "registry_dir": registry, "bucket": "workspace", "inputs": inputs}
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
	return registry, result.WorkspaceID
}

func connectBloodHTTPSession(t *testing.T, endpoint string) *bloodMCPSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "blood-http-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	if err != nil {
		t.Fatalf("connect blood mcp http: %v", err)
	}
	return &bloodMCPSession{ctx: ctx, session: session}
}

func bloodResourceText(t *testing.T, session *mcp.ClientSession, uri string) string {
	t.Helper()
	result, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(result.Contents) != 1 {
		t.Fatalf("read %s contents=%d", uri, len(result.Contents))
	}
	return result.Contents[0].Text
}

func startBloodWorkspaceHTTP(t *testing.T, files map[string]string, extra ...string) (string, string) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	args := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0"}, extra...)
	return startBloodMCPHTTPProcess(t, binary, args), wid
}

func checkBloodWorkspaceResourceOnlyHTTP(t *testing.T) {
	t.Helper()
	files := map[string]string{"docs/note.txt": "hello", "docs/other.txt": "other", "private/secret.txt": "hidden"}
	endpoint, wid := startBloodWorkspaceHTTP(t, files, "--workspace-files", "--resources-only", "--read-root", "docs")
	session := connectBloodHTTPSession(t, endpoint)
	defer func() { _ = session.session.Close() }()
	tools, err := session.session.ListTools(session.ctx, nil)
	if err != nil || len(tools.Tools) != 0 {
		t.Fatalf("resources-only tools=%d err=%v", len(tools.Tools), err)
	}
	resources, err := session.session.ListResources(session.ctx, nil)
	if err != nil || len(resources.Resources) != 1 {
		t.Fatalf("resources=%+v err=%v", resources, err)
	}
	var overview map[string]any
	if err := json.Unmarshal([]byte(bloodResourceText(t, session.session, "stow://workspaces/"+wid+"/v1")), &overview); err != nil {
		t.Fatal(err)
	}
	roots, _ := overview["read_roots"].([]any)
	if len(roots) != 1 || roots[0] != "docs" {
		t.Fatalf("http overview read_roots=%v", overview["read_roots"])
	}
	fileURI := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte("docs/note.txt"))
	if text := bloodResourceText(t, session.session, fileURI); text != "hello" {
		t.Fatalf("docs file=%q", text)
	}
	privateURI := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte("private/secret.txt"))
	if _, err := session.session.ReadResource(session.ctx, &mcp.ReadResourceParams{URI: privateURI}); err == nil {
		t.Fatal("http resource read widened to a file outside the read root")
	}
}

func checkBloodWorkspaceEditingHTTP(t *testing.T) {
	t.Helper()
	editFiles := map[string]string{"docs/note.txt": "hello", "private/secret.txt": "hidden"}
	editEndpoint, editWID := startBloodWorkspaceHTTP(t, editFiles, "--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced", "-max-file-bytes=5")
	editSession := connectBloodHTTPSession(t, editEndpoint)
	defer func() { _ = editSession.session.Close() }()
	observed := workspaceToolView(t, mustBloodTool(t, editSession.session, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"}))
	token, _ := observed["observation_token"].(string)
	if observed["text"] != "hello" || token == "" {
		t.Fatalf("http observed=%+v", observed)
	}
	tooLarge := mustBloodTool(t, editSession.session, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "toolong", "request_key": "too-large", "observation_token": token})
	if !tooLarge.IsError || !strings.Contains(toolResultText(tooLarge), "payload_too_large") {
		t.Fatalf("http oversized save=%+v", tooLarge)
	}
	checkClosedSaveSchema(t, editSession, "http-edit", "hello")
	saved := workspaceToolView(t, mustBloodTool(t, editSession.session, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "ok", "request_key": "http-edit", "observation_token": token}))
	if saved["outcome"] != "committed" || saved["object"].(map[string]any)["size"].(float64) != 2 {
		t.Fatalf("http saved=%+v", saved)
	}
	privateRead := mustBloodTool(t, editSession.session, "stow_workspace_file_read_for_save", map[string]any{"path": "private/secret.txt"})
	if !strings.Contains(toolResultText(privateRead), "unavailable") {
		t.Fatalf("http private read=%+v", privateRead)
	}
	privateSave := mustBloodTool(t, editSession.session, "stow_workspace_file_save", map[string]any{"path": "private/secret.txt", "text": "x", "request_key": "private", "replace": true})
	if !strings.Contains(toolResultText(privateSave), "unavailable") {
		t.Fatalf("http private save=%+v", privateSave)
	}
	if text := bloodResourceText(t, editSession.session, "stow://workspaces/"+editWID+"/files/"+base64.RawURLEncoding.EncodeToString([]byte("docs/note.txt"))); text != "ok" {
		t.Fatalf("http edited file=%q", text)
	}
}

func TestBloodMCPWorkspaceHTTPConfigPropagation(t *testing.T) {
	checkBloodWorkspaceResourceOnlyHTTP(t)
	checkBloodWorkspaceEditingHTTP(t)
}

func TestBloodMCPWorkspaceObservationCacheEvictsOldest(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 101; i++ {
		files[filepath.ToSlash(filepath.Join("big", fmt.Sprintf("file-%03d.txt", i)))] = "value"
	}
	for d := 0; d < 8; d++ {
		files[filepath.ToSlash(filepath.Join("dir-"+string(rune('a'+d)), "one.txt"))] = "one"
	}
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	process := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	defer process.close(t)
	bigURI := "stow://workspaces/" + wid + "/tree-pages/v1/" + base64.RawURLEncoding.EncodeToString([]byte("big"))
	var first struct {
		ObservationID string `json:"observation_id"`
		Page          struct {
			NextURI string `json:"next_uri"`
		} `json:"page"`
	}
	if err := json.Unmarshal([]byte(bloodResourceText(t, process.session, bigURI)), &first); err != nil {
		t.Fatal(err)
	}
	if first.ObservationID == "" || first.Page.NextURI == "" {
		t.Fatalf("big first page=%+v", first)
	}
	for d := 0; d < 8; d++ {
		uri := "stow://workspaces/" + wid + "/tree-pages/v1/" + base64.RawURLEncoding.EncodeToString([]byte("dir-"+string(rune('a'+d))))
		_ = bloodResourceText(t, process.session, uri)
	}
	if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: first.Page.NextURI}); err == nil {
		t.Fatal("evicted observation cursor still succeeded")
	}
	again := bloodResourceText(t, process.session, bigURI)
	if again == "" {
		t.Fatal("re-observing big directory returned empty page")
	}
}

func TestBloodMCPWorkspaceObservationRefusesReplacedDirectory(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 101; i++ {
		files[filepath.ToSlash(filepath.Join("big", fmt.Sprintf("file-%03d.txt", i)))] = "value"
	}
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	process := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	defer process.close(t)
	bigURI := "stow://workspaces/" + wid + "/tree-pages/v1/" + base64.RawURLEncoding.EncodeToString([]byte("big"))
	var first struct {
		Page struct {
			NextURI string `json:"next_uri"`
		} `json:"page"`
	}
	if err := json.Unmarshal([]byte(bloodResourceText(t, process.session, bigURI)), &first); err != nil {
		t.Fatal(err)
	}
	if first.Page.NextURI == "" {
		t.Fatal("missing continuation")
	}
	bigDir := filepath.Join(filepath.Dir(registry), "work", "big")
	if err := os.Rename(bigDir, bigDir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: first.Page.NextURI}); err == nil {
		t.Fatal("cursor after parent replacement succeeded")
	}
}

func TestBloodMCPWorkspaceObservationScanCapIncludesHiddenEntries(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "ok"})
	process := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	defer process.close(t)
	hidden := filepath.Join(filepath.Dir(registry), "work", "hidden")
	if err := os.Mkdir(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10001; i++ {
		name := fmt.Sprintf(".env.%05d", i)
		if err := os.WriteFile(filepath.Join(hidden, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	uri := "stow://workspaces/" + wid + "/tree-pages/v1/" + base64.RawURLEncoding.EncodeToString([]byte("hidden"))
	if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
		t.Fatal("hidden scan beyond 10000 entries succeeded")
	}
}

func TestBloodMCPWorkspaceObservationExpires(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 101; i++ {
		files[filepath.ToSlash(filepath.Join("big", fmt.Sprintf("file-%03d.txt", i)))] = "value"
	}
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	process := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	defer process.close(t)
	bigURI := "stow://workspaces/" + wid + "/tree-pages/v1/" + base64.RawURLEncoding.EncodeToString([]byte("big"))
	var first struct {
		ObservationID string `json:"observation_id"`
		Page          struct {
			NextURI string `json:"next_uri"`
		} `json:"page"`
	}
	if err := json.Unmarshal([]byte(bloodResourceText(t, process.session, bigURI)), &first); err != nil {
		t.Fatal(err)
	}
	if first.Page.NextURI == "" {
		t.Fatal("missing continuation")
	}
	snapshotPath := filepath.Join(registry, "mcp-workspace-observations", first.ObservationID+".json")
	encoded, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot map[string]any
	if err := json.Unmarshal(encoded, &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot["expires_ns"] = float64(0)
	updated, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapshotPath, updated, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: first.Page.NextURI}); err == nil {
		t.Fatal("expired observation cursor succeeded")
	}
}

func mustBloodTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("tool %s: %v", name, err)
	}
	return result
}

func toolResultText(result *mcp.CallToolResult) string {
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}
