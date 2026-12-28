package bloodapp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestBloodEditorDeadline(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid, append(editorFlags, "--timeout", "1ns")...)
	defer p.close(t)
	for _, op := range []string{"read_for_save", "save", "resolve_save"} {
		t.Run(op, func(t *testing.T) {
			args := map[string]any{"path": editorNote}
			if op != "read_for_save" {
				args["request_key"] = "late"
			}
			if op == "save" {
				args["replace"] = true
				args["text"] = "after"
			}
			result := bloodMCPRawCall(t, p, "stow_workspace_file_"+op, args)
			text := toolResultText(result)
			outcome := "not_committed"
			if op == "resolve_save" {
				outcome = "unknown"
			}
			bloodCheck(t, result.IsError && strings.Contains(text, `"code":"cancelled"`) && strings.Contains(text, `"outcome":"`+outcome+`"`) && !strings.Contains(text, "observation_token"), "expired %s: %s", op, text)
		})
	}
	root := filepath.Join(filepath.Dir(registry), "work")
	data, err := os.ReadFile(filepath.Join(root, editorNote))
	bloodMust(t, err, "payload")
	bloodCheck(t, string(data) == "before", "expired save changed payload")
	for _, pattern := range []string{filepath.Join(root, ".stow", "file-saves", "pending.json"), filepath.Join(root, ".stow", "file-saves", "receipts", "*.json"), filepath.Join(registry, "mcp-observations", "*.json")} {
		files, err := filepath.Glob(pattern)
		bloodMust(t, err, "deadline evidence")
		bloodCheck(t, len(files) == 0, "expired call persisted %v", files)
	}
}

func TestBloodEditorStartupRoots(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before", "docs2/file": "other"})
	root := filepath.Join(filepath.Dir(registry), "work")
	bloodMust(t, os.Symlink("docs", filepath.Join(root, "link")), "alias")
	many := []string{}
	for i := 0; i < 17; i++ {
		name := fmt.Sprintf("dir%d", i)
		bloodMust(t, os.Mkdir(filepath.Join(root, name), 0700), "root")
		many = append(many, name)
	}
	cases := []struct {
		name          string
		reads, writes []string
	}{
		{"missing-read", []string{"docs", "missing"}, []string{"docs"}},
		{"missing-write", nil, []string{"missing"}},
		{"file", nil, []string{editorNote}},
		{"sibling", []string{"docs"}, []string{"docs2"}},
		{"dot", []string{"docs"}, []string{"."}},
		{"symlink", nil, []string{"link"}},
		{"case", nil, []string{"DOCS"}},
		{"read-limit", many, []string{many[0]}},
		{"write-limit", nil, many},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--workspace-edit", "--coordination", "host_quiesced"}
			for _, r := range tc.reads {
				args = append(args, "--read-root", r)
			}
			for _, w := range tc.writes {
				args = append(args, "--write-root", w)
			}
			_, err := runBloodWorkspaceCLI(t, args...)
			_, statErr := os.Lstat(filepath.Join(root, ".stow", "file-saves"))
			bloodCheck(t, err != nil && os.IsNotExist(statErr), "invalid roots: startup=%v journal=%v", err, statErr)
		})
	}
	flags := []string{"--workspace-files", "--workspace-edit", "--coordination", "host_quiesced"}
	for _, r := range append(many[:16:16], many[0]) {
		flags = append(flags, "--read-root", r, "--write-root", r)
	}
	p := connectBloodWorkspaceMCP(t, registry, wid, flags...)
	defer p.close(t)
	bloodMCPCallTool(t, p, "stow_workspace_file_read_for_save", map[string]any{"path": "dir0/new"})
}

func editorSetMask(t *testing.T, registry, wid, mask string) {
	t.Helper()
	record := filepath.Join(registry, wid+".json")
	raw, err := os.ReadFile(record)
	bloodMust(t, err, "read authority")
	field := regexp.MustCompile(`"authority_mask":[0-9]+`)
	bloodCheck(t, field.Match(raw), "missing authority")
	bloodMust(t, os.WriteFile(record, field.ReplaceAll(raw, []byte(`"authority_mask":`+mask)), 0600), "set authority")
}

func editorDeny(t *testing.T, p *bloodMCPSession, op string, args map[string]any) {
	t.Helper()
	result := bloodMCPRawCall(t, p, "stow_workspace_file_"+op, args)
	text := toolResultText(result)
	bloodCheck(t, result.IsError && strings.Contains(text, `"code":"unavailable"`), "expected refusal: %s", text)
	if op == "resolve_save" {
		bloodCheck(t, strings.Contains(text, `"outcome":"unknown"`), "resolve disclosed outcome: %s", text)
	}
	for _, field := range []string{"generation", "sha256", "observation_token", "data_base64", "object", "replayed", editorNote} {
		bloodCheck(t, !strings.Contains(text, field), "disclosed %s: %s", field, text)
	}
}

func TestBloodEditorReadOnlyStartup(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	for _, mask := range []string{"0", "2"} {
		editorSetMask(t, registry, wid, mask)
		bloodRunWorkspaceFail(t, append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s"}, editorFlags...)...)
	}
	editorSetMask(t, registry, wid, "1")
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	obs := bloodMCPCallTool(t, p, "stow_workspace_file_read_for_save", map[string]any{"path": editorNote})
	bloodCheck(t, obs["text"] == "before" && obs["observation_token"] != nil, "read-only observation failed")
	save := map[string]any{"path": editorNote, "request_key": "new", "replace": true, "text": "after"}
	editorDeny(t, p, "save", save)
	editorSetMask(t, registry, wid, "3")
	editorDeny(t, p, "save", save)
	_, err := os.Stat(filepath.Join(filepath.Dir(registry), "work", ".stow", "file-saves"))
	bloodCheck(t, os.IsNotExist(err), "read-only open initialized journal: %v", err)
}

func TestBloodEditorLiveAuthority(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	editorSetMask(t, registry, wid, "3")
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer func() {
		if p != nil {
			p.close(t)
		}
	}()
	save := map[string]any{"path": editorNote, "request_key": "same", "replace": true, "text": "A"}
	req := map[string]any{"path": editorNote, "request_key": "same"}
	read := map[string]any{"path": editorNote}
	first := bloodMCPCallTool(t, p, "stow_workspace_file_save", save)
	assertReadOnly := func() {
		t.Helper()
		obs := bloodMCPCallTool(t, p, "stow_workspace_file_read_for_save", read)
		got := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", req)
		bloodCheck(t, obs["text"] == "A" && got["generation"] == first["generation"] && got["replayed"] == true, "read-only resolution failed")
		editorDeny(t, p, "save", save)
		editorDeny(t, p, "save", map[string]any{"path": editorNote, "request_key": "new", "replace": true, "text": "B"})
	}
	for _, mask := range []string{"0", "2"} {
		editorSetMask(t, registry, wid, mask)
		editorDeny(t, p, "read_for_save", read)
		editorDeny(t, p, "resolve_save", req)
		editorDeny(t, p, "save", save)
	}
	editorSetMask(t, registry, wid, "1")
	assertReadOnly()
	p.close(t)
	p = nil
	p = connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	assertReadOnly()
	editorSetMask(t, registry, wid, "3")
	assertReadOnly()
}

func TestBloodEditorPendingAuthority(t *testing.T) {
	registry, wid, _, pending, generation := interruptEditorSave(t, "published")
	flags := append(editorFlags, "--recover-file-saves")
	editorSetMask(t, registry, wid, "1")
	bloodRunWorkspaceFail(t, append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s"}, flags...)...)
	editorSetMask(t, registry, wid, "3")
	p := connectBloodWorkspaceMCP(t, registry, wid, flags...)
	defer p.close(t)
	req := map[string]any{"path": editorNote, "request_key": "lost"}
	editorSetMask(t, registry, wid, "1")
	editorDeny(t, p, "resolve_save", req)
	_, err := os.Stat(pending)
	bloodMust(t, err, "read-only resolution cleared pending")
	editorSetMask(t, registry, wid, "3")
	got := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", req)
	bloodCheck(t, got["generation"] == generation, "recovery lost generation")
}
