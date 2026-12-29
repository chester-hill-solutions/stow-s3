package bloodapp

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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

// A rejected save must leave both the target and the next save's request key untouched.
func checkClosedSaveSchema(t *testing.T, session *bloodMCPSession, key, original string) {
	t.Helper()
	for _, field := range []string{"if_match", "bucket"} {
		result := bloodMCPRawCall(t, session, "stow_workspace_file_save", map[string]any{
			"path": "docs/note.txt", "text": "bad", "replace": true, "request_key": key, field: "wrong",
		})
		bloodCheck(t, result.IsError && strings.Contains(toolResultText(result), "invalid"), "accepted %s: %s", field, toolResultText(result))
	}
	view := bloodMCPCallTool(t, session, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	bloodCheck(t, view["text"] == original, "rejected save changed target: %+v", view)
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
	checkClosedSaveSchema(t, process, "lifecycle-save", "before")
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
	bloodCheckCheckpointModes(t, fixture.registry, first)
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
	bloodReplaceWithLink(t, filepath.Join(fixture.registry, "checkpoints", checkpointID, "files", "docs"))
	_, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: largeRangeURI})
	bloodCheck(t, err != nil, "checkpoint range followed a linked directory")
}
