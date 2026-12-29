package bloodapp

import (
	"encoding/base64"
	"testing"
)

// Replaying a lost save response must not rewind a later edit. Capture and
// inspect the result through independent CLI and read-only MCP processes.
func TestBloodEditorReplayAcrossCapture(t *testing.T) {
	flags := []string{"--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced"}
	fixture := startBloodWorkspaceMCPFixture(t, flags...)
	const path = "docs/note.txt"
	first := map[string]any{"path": path, "text": "first", "request_key": "first-save", "replace": true}
	var generation string
	func() {
		defer fixture.process.close(t)
		save := bloodMCPCallTool(t, fixture.process, "stow_workspace_file_save", first)
		generation, _ = save["generation"].(string)
		bloodCheck(t, save["outcome"] == "committed" && generation != "", "first save=%v", save)
		next := bloodMCPCallTool(t, fixture.process, "stow_workspace_file_save", map[string]any{
			"path": path, "text": "second", "request_key": "second-save", "replace": true,
		})
		bloodCheck(t, next["outcome"] == "committed" && next["generation"] != generation, "second save=%v", next)
	}()
	func() {
		editor := connectBloodWorkspaceMCP(t, fixture.registry, fixture.wid, flags...)
		defer editor.close(t)
		replay := bloodMCPCallTool(t, editor, "stow_workspace_file_save", first)
		if replay["replayed"] != true || replay["generation"] != generation {
			t.Errorf("replay=%v", replay)
		}
	}()
	checkpoint := bloodCheckpointID(t, fixture.registry, fixture.wid)
	reader := connectBloodWorkspaceMCP(t, fixture.registry, fixture.wid, "--workspace-files", "--resources-only", "--checkpoint-id", checkpoint, "--read-root", "docs")
	defer reader.close(t)
	uri := "stow://workspaces/" + fixture.wid + "/checkpoints/" + checkpoint + "/files/" + base64.RawURLEncoding.EncodeToString([]byte(path))
	saved := bloodCheckpointRead(t, reader, uri)
	bloodCheck(t, saved == "second", "checkpoint contains %q after replay", saved)
}
