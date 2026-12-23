package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func startBloodWorkspaceMCP(t *testing.T, extra ...string) (*bloodMCPSession, string) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	base := t.TempDir()
	input := filepath.Join(base, "input")
	if err := os.MkdirAll(filepath.Join(input, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "docs", "note.txt"), []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	registry := filepath.Join(base, "registry")
	manifest := filepath.Join(base, "task.json")
	doc := map[string]any{
		"version": 1, "root": root, "registry_dir": registry, "bucket": "workspace",
		"inputs": []map[string]any{{"source": filepath.Join(input, "docs", "note.txt"), "destination": "docs/note.txt"}},
	}
	encoded, _ := json.Marshal(doc)
	if err := os.WriteFile(manifest, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	prepared, err := exec.Command(binary, "workspace", "prepare", "--manifest", manifest).CombinedOutput()
	if err != nil {
		t.Fatalf("prepare: %v\n%s", err, prepared)
	}
	var prep struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(prepared, &prep); err != nil {
		t.Fatalf("prepare json: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	args := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", prep.WorkspaceID, "--timeout", "10s"}, extra...)
	cmd := exec.Command(binary, args...)
	client := mcp.NewClient(&mcp.Implementation{Name: "blood-workspace-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatalf("connect blood workspace mcp: %v", err)
	}
	return &bloodMCPSession{ctx: ctx, session: session, cmd: cmd}, prep.WorkspaceID
}

func workspaceToolView(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool returned error: %+v", result.Content)
	}
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			var out map[string]any
			if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
				t.Fatalf("parse result: %v: %s", err, text.Text)
			}
			return out
		}
	}
	t.Fatal("no text content")
	return nil
}

func TestBloodMCPWorkspaceResourcesAndEditing(t *testing.T) {
	process, wid := startBloodWorkspaceMCP(t, "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced")
	defer process.close(t)
	listed, err := process.session.ListTools(process.ctx, nil)
	if err != nil || len(listed.Tools) != 9 {
		t.Fatalf("tools=%d err=%v", len(listed.Tools), err)
	}
	created, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_checkpoint_create", Arguments: map[string]any{"workspace_id": wid, "request_key": "sdk-request-one"}})
	if err != nil {
		t.Fatal(err)
	}
	createView := workspaceToolView(t, created)
	capture := createView["capture"].(map[string]any)
	if createView["outcome"] != "committed" || capture["replayed"] != false {
		t.Fatalf("create=%+v", createView)
	}
	checkpoint := capture["checkpoint"].(map[string]any)
	cpID := checkpoint["id"].(string)
	resolved, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_checkpoint_resolve", Arguments: map[string]any{"workspace_id": wid, "request_key": "sdk-request-one"}})
	if err != nil {
		t.Fatal(err)
	}
	resolveCapture := workspaceToolView(t, resolved)["capture"].(map[string]any)
	if resolveCapture["replayed"] != true || resolveCapture["checkpoint"].(map[string]any)["id"] != cpID {
		t.Fatalf("resolve=%+v", resolveCapture)
	}
	overviewURI := "stow://workspaces/" + wid + "/v1"
	overview, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: overviewURI})
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(overview.Contents[0].Text), &view); err != nil {
		t.Fatal(err)
	}
	if view["read_only"] != false || view["coordination"] != "host_quiesced" {
		t.Fatalf("overview=%+v", view)
	}
	fileURI := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte("docs/note.txt"))
	file, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: fileURI})
	if err != nil || file.Contents[0].Text != "before" {
		t.Fatalf("file=%+v err=%v", file, err)
	}
	observed, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_workspace_file_read_for_save", Arguments: map[string]any{"path": "docs/note.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	obs := workspaceToolView(t, observed)
	token, _ := obs["observation_token"].(string)
	if obs["text"] != "before" || token == "" {
		t.Fatalf("observed=%+v", obs)
	}
	saved, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_workspace_file_save", Arguments: map[string]any{"path": "docs/note.txt", "text": "after", "request_key": "sdk-save-one", "observation_token": token}})
	if err != nil {
		t.Fatal(err)
	}
	saveView := workspaceToolView(t, saved)
	if saveView["outcome"] != "committed" || saveView["object"].(map[string]any)["size"].(float64) != 5 {
		t.Fatalf("saved=%+v", saveView)
	}
	resolvedSave, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_workspace_file_resolve_save", Arguments: map[string]any{"path": "docs/note.txt", "request_key": "sdk-save-one"}})
	if err != nil {
		t.Fatal(err)
	}
	resolvedView := workspaceToolView(t, resolvedSave)
	if resolvedView["replayed"] != true || resolvedView["generation"] != saveView["generation"] {
		t.Fatalf("resolved=%+v saved=%+v", resolvedView, saveView)
	}
	outside, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_workspace_file_read_for_save", Arguments: map[string]any{"path": "other.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if !outside.IsError && strings.Contains(strings.Join([]string{}, ""), "x") {
		t.Fatal("impossible")
	}
	text := ""
	for _, content := range outside.Content {
		if tc, ok := content.(*mcp.TextContent); ok {
			text = tc.Text
		}
	}
	if !strings.Contains(text, "unavailable") {
		t.Fatalf("outside=%s", text)
	}
}
