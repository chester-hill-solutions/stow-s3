package main

import (
	"bytes"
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

type bloodWorkspaceMCPFixture struct {
	process  *bloodMCPSession
	wid      string
	registry string
}

func startBloodWorkspaceMCP(t *testing.T, extra ...string) (*bloodMCPSession, string) {
	t.Helper()
	fixture := startBloodWorkspaceMCPFixture(t, extra...)
	return fixture.process, fixture.wid
}

func startBloodWorkspaceMCPFixture(t *testing.T, extra ...string) bloodWorkspaceMCPFixture {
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
	large := make([]byte, 90_000)
	for index := range large {
		large[index] = byte(index * 17)
	}
	if err := os.WriteFile(filepath.Join(input, "docs", "large.bin"), large, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "docs", "empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "docs", "binary.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "docs", "picture.png"), []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}, 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	registry := filepath.Join(base, "registry")
	manifest := filepath.Join(base, "task.json")
	doc := map[string]any{
		"version": 1, "root": root, "registry_dir": registry, "bucket": "workspace",
		"inputs": []map[string]any{
			{"source": filepath.Join(input, "docs", "note.txt"), "destination": "docs/note.txt"},
			{"source": filepath.Join(input, "docs", "large.bin"), "destination": "docs/large.bin"},
			{"source": filepath.Join(input, "docs", "empty.txt"), "destination": "docs/empty.txt"},
			{"source": filepath.Join(input, "docs", "binary.bin"), "destination": "docs/binary.bin"},
			{"source": filepath.Join(input, "docs", "picture.png"), "destination": "docs/picture.png"},
		},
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
	process := connectBloodWorkspaceMCP(t, registry, prep.WorkspaceID, extra...)
	return bloodWorkspaceMCPFixture{process: process, wid: prep.WorkspaceID, registry: registry}
}

func connectBloodWorkspaceMCP(t *testing.T, registry, wid string, extra ...string) *bloodMCPSession {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	args := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s"}, extra...)
	cmd := exec.Command(binary, args...)
	client := mcp.NewClient(&mcp.Implementation{Name: "blood-workspace-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatalf("connect blood workspace mcp: %v", err)
	}
	return &bloodMCPSession{ctx: ctx, session: session, cmd: cmd}
}

func workspaceToolView(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool returned error: %s", toolResultText(result))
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

func bloodMCPCreateCheckpoint(t *testing.T, process *bloodMCPSession, wid, key string) string {
	t.Helper()
	created, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_checkpoint_create", Arguments: map[string]any{"workspace_id": wid, "request_key": key}})
	if err != nil {
		t.Fatal(err)
	}
	createView := workspaceToolView(t, created)
	capture := createView["capture"].(map[string]any)
	if createView["outcome"] != "committed" || capture["replayed"] != false {
		t.Fatalf("create=%+v", createView)
	}
	return capture["checkpoint"].(map[string]any)["id"].(string)
}

func bloodMCPResolveCheckpoint(t *testing.T, process *bloodMCPSession, wid, key, checkpointID string) {
	t.Helper()
	resolved, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_checkpoint_resolve", Arguments: map[string]any{"workspace_id": wid, "request_key": key}})
	if err != nil {
		t.Fatal(err)
	}
	resolveCapture := workspaceToolView(t, resolved)["capture"].(map[string]any)
	if resolveCapture["replayed"] != true || resolveCapture["checkpoint"].(map[string]any)["id"] != checkpointID {
		t.Fatalf("resolve=%+v", resolveCapture)
	}
}

func bloodMCPCallTool(t *testing.T, process *bloodMCPSession, name string, args map[string]any) map[string]any {
	t.Helper()
	result, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return workspaceToolView(t, result)
}

func assertBloodWorkspaceOverview(t *testing.T, process *bloodMCPSession, wid string) {
	t.Helper()
	overview, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: "stow://workspaces/" + wid + "/v1"})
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
}

func assertBloodWorkspaceEditing(t *testing.T, process *bloodMCPSession) {
	t.Helper()
	obs := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	token, _ := obs["observation_token"].(string)
	if obs["text"] != "before" || token == "" {
		t.Fatalf("observed=%+v", obs)
	}
	saveView := bloodMCPCallTool(t, process, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "after", "request_key": "sdk-save-one", "observation_token": token})
	if saveView["outcome"] != "committed" || saveView["object"].(map[string]any)["size"].(float64) != 5 {
		t.Fatalf("saved=%+v", saveView)
	}
	resolvedView := bloodMCPCallTool(t, process, "stow_workspace_file_resolve_save", map[string]any{"path": "docs/note.txt", "request_key": "sdk-save-one"})
	if resolvedView["replayed"] != true || resolvedView["generation"] != saveView["generation"] {
		t.Fatalf("resolved=%+v saved=%+v", resolvedView, saveView)
	}
	outside, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: "stow_workspace_file_read_for_save", Arguments: map[string]any{"path": "other.txt"}})
	if err != nil {
		t.Fatal(err)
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

func TestBloodMCPWorkspaceResourcesAndEditing(t *testing.T) {
	process, wid := startBloodWorkspaceMCP(t, "--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced")
	defer process.close(t)
	listed, err := process.session.ListTools(process.ctx, nil)
	if err != nil || len(listed.Tools) != 9 {
		t.Fatalf("tools=%d err=%v", len(listed.Tools), err)
	}
	checkpointID := bloodMCPCreateCheckpoint(t, process, wid, "sdk-request-one")
	bloodMCPResolveCheckpoint(t, process, wid, "sdk-request-one", checkpointID)
	assertBloodWorkspaceOverview(t, process, wid)
	assertBloodWorkspaceEditing(t, process)
}

type bloodCheckpointOverview struct {
	ManifestSHA256 string   `json:"manifest_sha256"`
	View           string   `json:"view"`
	RootURI        string   `json:"root_uri"`
	ReadRoots      []string `json:"read_roots"`
}

type bloodCheckpointPage struct {
	Entries []struct {
		Path     string `json:"path"`
		Kind     string `json:"kind"`
		URI      string `json:"uri"`
		RangeURI string `json:"range_uri"`
	} `json:"entries"`
}

func bloodCheckpointRead(t *testing.T, process *bloodMCPSession, uri string) string {
	t.Helper()
	result, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	return result.Contents[0].Text
}

func bloodCheckpointReadPage(t *testing.T, process *bloodMCPSession, uri string) bloodCheckpointPage {
	t.Helper()
	var page bloodCheckpointPage
	if err := json.Unmarshal([]byte(bloodCheckpointRead(t, process, uri)), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func assertBloodCheckpointSurface(t *testing.T, process *bloodMCPSession, fixture bloodWorkspaceMCPFixture, checkpointID string) bloodCheckpointOverview {
	t.Helper()
	tools, err := process.session.ListTools(process.ctx, nil)
	if err != nil || len(tools.Tools) != 0 {
		t.Fatalf("checkpoint resource-only tools=%d err=%v", len(tools.Tools), err)
	}
	resources, err := process.session.ListResources(process.ctx, nil)
	if err != nil || len(resources.Resources) != 1 || resources.Resources[0].Name != "Checkpoint overview" {
		t.Fatalf("checkpoint resources=%+v err=%v", resources, err)
	}
	overviewURI := "stow://workspaces/" + fixture.wid + "/checkpoints/" + checkpointID + "/v1"
	var overview bloodCheckpointOverview
	if err := json.Unmarshal([]byte(bloodCheckpointRead(t, process, overviewURI)), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.ManifestSHA256 == "" || overview.View != "checkpoint files" || overview.RootURI == "" || len(overview.ReadRoots) != 1 || overview.ReadRoots[0] != "docs" {
		t.Fatalf("checkpoint overview=%+v", overview)
	}
	return overview
}

func bloodCheckpointDocsRangeURIs(t *testing.T, process *bloodMCPSession, overview bloodCheckpointOverview) (string, string) {
	t.Helper()
	rootPage := bloodCheckpointReadPage(t, process, overview.RootURI)
	if len(rootPage.Entries) != 1 || rootPage.Entries[0].Path != "docs" || rootPage.Entries[0].Kind != "directory" {
		t.Fatalf("checkpoint root page=%+v", rootPage.Entries)
	}
	docsPage := bloodCheckpointReadPage(t, process, rootPage.Entries[0].URI)
	var largeRangeURI, emptyRangeURI string
	for _, entry := range docsPage.Entries {
		switch entry.Path {
		case "docs/large.bin":
			largeRangeURI = entry.RangeURI
		case "docs/empty.txt":
			emptyRangeURI = entry.RangeURI
		}
	}
	if largeRangeURI == "" || emptyRangeURI == "" {
		t.Fatalf("checkpoint docs page=%+v", docsPage.Entries)
	}
	return largeRangeURI, emptyRangeURI
}

func assertBloodCheckpointRange(t *testing.T, process *bloodMCPSession, uri string) {
	t.Helper()
	var rangeView struct {
		Offset     int    `json:"offset"`
		Length     int    `json:"length"`
		SHA256     string `json:"sha256"`
		NextURI    string `json:"next_uri"`
		BlobBase64 string `json:"blob_base64"`
	}
	if err := json.Unmarshal([]byte(bloodCheckpointRead(t, process, uri)), &rangeView); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(rangeView.BlobBase64)
	if err != nil || rangeView.Offset != 0 || rangeView.Length != 65536 || len(decoded) != 65536 || rangeView.NextURI == "" || rangeView.SHA256 == "" {
		t.Fatalf("checkpoint range=%+v decoded=%d err=%v", rangeView, len(decoded), err)
	}
}

func assertBloodCheckpointRefusals(t *testing.T, process *bloodMCPSession, fixture bloodWorkspaceMCPFixture, checkpointID, wholeLargeURI string) {
	t.Helper()
	if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: wholeLargeURI}); err == nil {
		t.Fatal("checkpoint whole-file resource accepted a file over 64 KiB")
	}
	for _, uri := range []string{
		"stow://workspaces/" + fixture.wid + "/v1",
		"stow://workspaces/" + fixture.wid + "/checkpoints/" + checkpointID + "/ranges/v1/" + base64.RawURLEncoding.EncodeToString([]byte("docs/large.bin")) + "/00/10",
	} {
		if _, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Fatalf("checkpoint resource unexpectedly read %q", uri)
		}
	}
}

func TestBloodMCPWorkspaceBinaryFileResources(t *testing.T) {
	process, wid := startBloodWorkspaceMCP(t, "--workspace-files", "--read-root", "docs")
	defer process.close(t)
	cases := []struct {
		path string
		mime string
		blob []byte
		text string
	}{
		{path: "docs/note.txt", mime: "text/plain; charset=utf-8", text: "before"},
		{path: "docs/binary.bin", mime: "application/octet-stream", blob: []byte{0x00, 0x01, 0x02, 0xff}},
		{path: "docs/picture.png", mime: "image/png", blob: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}},
		{path: "docs/empty.txt", mime: "text/plain; charset=utf-8", blob: []byte{}},
	}
	for _, tc := range cases {
		uri := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte(tc.path))
		result, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil || len(result.Contents) != 1 {
			t.Fatalf("read %s: %+v err=%v", tc.path, result, err)
		}
		content := result.Contents[0]
		if content.MIMEType != tc.mime {
			t.Fatalf("%s mime=%q want=%q", tc.path, content.MIMEType, tc.mime)
		}
		if tc.blob != nil {
			if !bytes.Equal(content.Blob, tc.blob) || content.Text != "" {
				t.Fatalf("%s blob=%x text=%q", tc.path, content.Blob, content.Text)
			}
			continue
		}
		if content.Text != tc.text || len(content.Blob) != 0 {
			t.Fatalf("%s text=%q blob=%x", tc.path, content.Text, content.Blob)
		}
	}
}

func bloodMCPRawCall(t *testing.T, process *bloodMCPSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := process.session.CallTool(process.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func bloodMCPExpireObservation(t *testing.T, registry, token string) {
	t.Helper()
	path := filepath.Join(registry, "mcp-observations", token+".json")
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	document["expires_ns"] = float64(0)
	updated, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBloodMCPWorkspaceFileObservationLifecycle(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced")
	defer fixture.process.close(t)
	process := fixture.process
	tooLarge := bloodMCPRawCall(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/large.bin"})
	bloodCheck(t, tooLarge.IsError, "oversized observation=%s", toolResultText(tooLarge))
	bloodCheck(t, strings.Contains(toolResultText(tooLarge), "payload_too_large"), "oversized observation=%s", toolResultText(tooLarge))
	absent := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/missing.txt"})
	bloodCheck(t, absent["absent"] == true, "absent observation=%#v", absent)
	bloodCheck(t, absent["data_base64"] == "" && absent["text"] == "" && absent["mode"].(float64) == 0 && absent["expires_at"] != nil, "absent observation=%#v", absent)
	binaryObs := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/binary.bin"})
	_, hasText := binaryObs["text"]
	bloodCheck(t, !hasText, "binary observation carried text: %+v", binaryObs)
	bloodCheck(t, binaryObs["data_base64"] == base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0x02, 0xff}), "binary observation=%+v", binaryObs)
	bloodCheck(t, binaryObs["expires_at"] != nil, "binary observation=%+v", binaryObs)
	observed := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	token, _ := observed["observation_token"].(string)
	bloodCheck(t, observed["text"] == "before" && token != "" && observed["expires_at"] != nil && observed["modified"] != nil, "observation=%+v", observed)
	save := bloodMCPCallTool(t, process, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "after", "request_key": "lifecycle-save", "observation_token": token})
	bloodCheck(t, save["outcome"] == "committed", "save=%+v", save)
	conflict := bloodMCPRawCall(t, process, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "stale", "request_key": "lifecycle-second", "observation_token": token})
	bloodCheck(t, conflict.IsError && strings.Contains(toolResultText(conflict), "conflict"), "reused observation after save=%s", toolResultText(conflict))
	fresh := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	releaseToken, _ := fresh["observation_token"].(string)
	released := bloodMCPCallTool(t, process, "stow_workspace_file_release_observation", map[string]any{"observation_token": releaseToken})
	bloodCheck(t, released["released"] == true, "release=%+v", released)
	repeat := bloodMCPRawCall(t, process, "stow_workspace_file_release_observation", map[string]any{"observation_token": releaseToken})
	bloodCheck(t, repeat.IsError && strings.Contains(toolResultText(repeat), "invalid_observation"), "repeat release=%s", toolResultText(repeat))
	expiring := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	expiredToken, _ := expiring["observation_token"].(string)
	bloodMCPExpireObservation(t, fixture.registry, expiredToken)
	expiredSave := bloodMCPRawCall(t, process, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "expired", "request_key": "expired-save", "observation_token": expiredToken})
	bloodCheck(t, expiredSave.IsError && strings.Contains(toolResultText(expiredSave), "invalid_observation"), "expired save=%s", toolResultText(expiredSave))
	expiredRelease := bloodMCPRawCall(t, process, "stow_workspace_file_release_observation", map[string]any{"observation_token": expiredToken})
	bloodCheck(t, expiredRelease.IsError && strings.Contains(toolResultText(expiredRelease), "invalid_observation"), "expired release=%s", toolResultText(expiredRelease))
}

func TestBloodMCPWorkspaceFileObservationCapacity(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced")
	defer fixture.process.close(t)
	process := fixture.process
	tokens := make([]string, 0, 64)
	for i := 0; i < 64; i++ {
		observed := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
		token, _ := observed["observation_token"].(string)
		if token == "" {
			t.Fatalf("observation %d=%+v", i, observed)
		}
		tokens = append(tokens, token)
	}
	full := bloodMCPRawCall(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	if !full.IsError {
		t.Fatalf("65th observation succeeded: %s", toolResultText(full))
	}
	released := bloodMCPCallTool(t, process, "stow_workspace_file_release_observation", map[string]any{"observation_token": tokens[0]})
	if released["released"] != true {
		t.Fatalf("release=%+v", released)
	}
	afterRelease := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	if afterRelease["observation_token"] == "" {
		t.Fatalf("read after release=%+v", afterRelease)
	}
	bloodMCPExpireObservation(t, fixture.registry, tokens[1])
	afterExpiry := bloodMCPCallTool(t, process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	if afterExpiry["observation_token"] == "" {
		t.Fatalf("read after expiry=%+v", afterExpiry)
	}
	if _, err := os.Stat(filepath.Join(fixture.registry, "mcp-observations", tokens[1]+".json")); !os.IsNotExist(err) {
		t.Fatalf("expired observation file still present: %v", err)
	}
}

func TestBloodMCPWorkspaceCheckpointTimeout(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--timeout", "1ns")
	defer fixture.process.close(t)
	result := bloodMCPRawCall(t, fixture.process, "stow_checkpoint_create", map[string]any{"workspace_id": fixture.wid, "request_key": "mcp-timeout"})
	if !result.IsError {
		t.Fatalf("timed-out MCP capture succeeded: %s", toolResultText(result))
	}
	var failed struct {
		Outcome string `json:"outcome"`
		Error   struct {
			Code  string `json:"code"`
			Phase string `json:"phase"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(toolResultText(result)), &failed); err != nil {
		t.Fatalf("decode cancelled MCP capture=%v", err)
	}
	if failed.Outcome != "not_committed" || failed.Error.Code != "cancelled" || failed.Error.Phase != "capture" {
		t.Fatalf("cancelled MCP capture=%+v", failed)
	}
	if entries, err := os.ReadDir(filepath.Join(fixture.registry, "checkpoints")); err == nil && len(entries) != 0 {
		t.Fatalf("cancelled MCP capture published checkpoints: %v", entries)
	}
	resolved := bloodMCPCallTool(t, fixture.process, "stow_checkpoint_resolve", map[string]any{"workspace_id": fixture.wid, "request_key": "mcp-timeout"})
	if resolved["outcome"] != "not_found" {
		t.Fatalf("resolve after cancelled MCP capture=%+v", resolved)
	}
}
func TestBloodMCPWorkspacePortableCheckpointObjectsAndDiff(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced")
	defer fixture.process.close(t)
	first := bloodMCPCreateCheckpoint(t, fixture.process, fixture.wid, "mcp-portable-one")
	observed := bloodMCPCallTool(t, fixture.process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	token, _ := observed["observation_token"].(string)
	saved := bloodMCPCallTool(t, fixture.process, "stow_workspace_file_save", map[string]any{"path": "docs/note.txt", "text": "later", "request_key": "mcp-portable-save", "observation_token": token})
	if saved["outcome"] != "committed" {
		t.Fatalf("save=%+v", saved)
	}
	second := bloodMCPCreateCheckpoint(t, fixture.process, fixture.wid, "mcp-portable-two")
	inspect := bloodMCPCallTool(t, fixture.process, "stow_checkpoint_inspect", map[string]any{"checkpoint_id": first})
	entries, _ := inspect["entries"].([]any)
	kinds := map[string]bool{}
	for _, raw := range entries {
		item := raw.(map[string]any)
		kinds[item["kind"].(string)] = true
	}
	if !kinds["file"] || !kinds["object"] || !kinds["bucket"] {
		t.Fatalf("inspect kinds=%v", kinds)
	}
	diff := bloodMCPCallTool(t, fixture.process, "stow_checkpoint_diff", map[string]any{"from_id": first, "to_id": second})
	diffEntries, _ := diff["entries"].([]any)
	foundFileChange, foundObjectChange := false, false
	for _, raw := range diffEntries {
		item := raw.(map[string]any)
		switch item["kind"] {
		case "change":
			change := item["change"].(map[string]any)
			if change["path"] == "docs/note.txt" {
				foundFileChange = true
			}
		case "object_change":
			change := item["object_change"].(map[string]any)
			if change["key"] == "docs/note.txt" && change["kind"] == "changed" {
				foundObjectChange = true
			}
		}
	}
	if !foundFileChange || !foundObjectChange {
		t.Fatalf("diff entries=%+v", diffEntries)
	}
}
func TestBloodMCPWorkspaceCheckpointResources(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--workspace-files", "--read-root", "docs")
	checkpointID := bloodMCPCreateCheckpoint(t, fixture.process, fixture.wid, "sdk-checkpoint-resources")
	fixture.process.close(t)

	process := connectBloodWorkspaceMCP(t, fixture.registry, fixture.wid, "--workspace-files", "--resources-only", "--checkpoint-id", checkpointID, "--read-root", "docs")
	defer process.close(t)
	overview := assertBloodCheckpointSurface(t, process, fixture, checkpointID)
	largeRangeURI, emptyRangeURI := bloodCheckpointDocsRangeURIs(t, process, overview)
	assertBloodCheckpointRange(t, process, largeRangeURI)
	emptyText := bloodCheckpointRead(t, process, emptyRangeURI)
	if !strings.Contains(emptyText, `"text":""`) {
		t.Fatalf("empty checkpoint range=%s", emptyText)
	}
	wholeLargeURI := "stow://workspaces/" + fixture.wid + "/checkpoints/" + checkpointID + "/files/" + base64.RawURLEncoding.EncodeToString([]byte("docs/large.bin"))
	assertBloodCheckpointRefusals(t, process, fixture, checkpointID, wholeLargeURI)
}
