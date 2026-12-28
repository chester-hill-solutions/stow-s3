package bloodapp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func workspaceEditorEndpoint(t *testing.T, files map[string]string, extra ...string) (endpoint, registry string) {
	t.Helper()
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	args := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0"}, editorFlags...)
	return startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), append(args, extra...)), registry
}

func checkWorkspaceNote(t *testing.T, registry, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(filepath.Dir(registry), "work", editorNote))
	bloodMust(t, err, "read workspace note")
	bloodCheck(t, string(got) == want, "workspace note: got %d bytes (%.32q), want %d bytes", len(got), got, len(want))
}

// Check both copies of the tool result and the nested MCP error flag.
func workspacePost(t *testing.T, endpoint, line string) (string, bloodMCPView) {
	t.Helper()
	out := postObjectRPC(t, endpoint, line, http.StatusOK)
	var reply struct {
		ID     json.RawMessage
		Error  *struct{ Code int }
		Result *struct {
			IsError           *bool
			StructuredContent bloodMCPView
			Content           []struct{ Text string }
		}
	}
	bloodMust(t, json.Unmarshal(out, &reply), "decode workspace RPC")
	if reply.Error != nil {
		bloodCheck(t, reply.Result == nil && reply.Error.Code != 0, "invalid RPC error: %.160s", out)
		return string(reply.ID), nil
	}
	r := reply.Result
	bloodCheck(t, r != nil && r.IsError != nil && len(r.Content) == 1, "missing tool result: %.160s", out)
	var text bloodMCPView
	bloodMust(t, json.Unmarshal([]byte(r.Content[0].Text), &text), "decode workspace tool text")
	bloodCheck(t, text != nil && reflect.DeepEqual(text, r.StructuredContent) && *r.IsError == (bloodMCPErrorCode(text) != ""), "inconsistent tool result: %.160s", out)
	return string(reply.ID), text
}

const workspaceSavePrefix = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"stow_workspace_file_save","arguments":`

func TestBloodMCPWorkspaceHTTPRejectedSaves(t *testing.T) {
	endpoint, registry := workspaceEditorEndpoint(t, map[string]string{editorNote: "before"})
	const save = workspaceSavePrefix + `{"path":"docs/note.txt","request_key":"wire","text":"after","replace":true}}}`
	postObjectRPC(t, endpoint, strings.Replace(save, `"id":7,`, "", 1), http.StatusAccepted)
	checkWorkspaceNote(t, registry, "before")
	for _, tc := range []struct{ name, old, replacement string }{
		{"null ID", `"id":7`, `"id":null`},
		{"duplicate ID", `"id":7`, `"id":7,"\u0069d":8`},
		{"oversized ID", `"id":7`, `"id":"` + strings.Repeat("a", 256<<10) + `"`},
		{"duplicate method", `"method":`, `"method":"tools/call","m\u0065thod":`},
		{"duplicate params", `"params":`, `"params":{},"params":`},
		{"duplicate name", `"name":`, `"name":"stow_workspace_file_save","n\u0061me":`},
		{"duplicate arguments", `"arguments":`, `"arguments":{},"arguments":`},
		{"null arguments", `"arguments":`, `"arguments":null,"ignored":`},
		{"duplicate workspace", `"path":`, `"workspace_id":"ws_other","workspace_id":"","path":`},
		{"duplicate path", `"path":`, `"path":"docs/note.txt","p\u0061th":`},
		{"duplicate key", `"request_key":`, `"request_key":"other","request_key":`},
		{"invalid workspace", `"path":`, `"workspace_id":false,"path":`},
		{"outside workspace", `"path":`, `"workspace_id":"ws_other","path":`},
		{"trailing value", `true}}}`, `true}}}{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, view := workspacePost(t, endpoint, strings.Replace(save, tc.old, tc.replacement, 1))
			checkWorkspaceNote(t, registry, "before")
			if tc.old == `"id":7` {
				bloodCheck(t, view == nil && id == "null", "expected RPC error with null ID, got %.32s", id)
			} else {
				bloodCheck(t, view == nil || bloodMCPErrorCode(view) != "", "accepted invalid save")
			}
		})
	}
	// Rejected calls must leave the request key free for a first commit.
	id, view := workspacePost(t, endpoint, strings.Replace(save, `"path"`, `"p\u0061th"`, 1))
	bloodCheck(t, id == "7" && view["outcome"] == "committed" && view["replayed"] == false, "valid escaped save failed or replayed: %v", view)
	checkWorkspaceNote(t, registry, "after")
}

func TestBloodMCPWorkspaceCheckpointSelectors(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid)
	defer p.close(t)
	first := bloodMCPCreateCheckpoint(t, p, wid, "parent")
	for _, bad := range []map[string]any{
		{"parent_id": first, "parent_checkpoint_id": first},
		{"parent_id": false}, {"max_files": "1"}, {"max_bytes": nil},
		{"workspace_id": "ws_other"},
	} {
		bad["request_key"] = "child"
		result := bloodMCPRawCall(t, p, "stow_checkpoint_create", bad)
		bloodCheck(t, result.IsError && strings.Contains(toolResultText(result), "invalid_request"), "selectors %v: %.160s", bad, toolResultText(result))
	}
	child := bloodMCPCallTool(t, p, "stow_checkpoint_create", map[string]any{"workspace_id": wid, "request_key": "child", "parent_checkpoint_id": first})
	capture := child["capture"].(map[string]any)
	cp := capture["checkpoint"].(map[string]any)
	bloodCheck(t, capture["replayed"] == false && cp["parent_id"] == first, "child capture: %v", capture)
	for _, bad := range []map[string]any{
		{"from_id": first, "from": cp["id"], "to_id": cp["id"]},
		{"from": first, "to_id": first, "to": cp["id"]},
		{"from": first, "to": cp["id"], "cursor": false},
	} {
		result := bloodMCPRawCall(t, p, "stow_checkpoint_diff", bad)
		bloodCheck(t, result.IsError, "accepted diff selectors %v", bad)
	}
	canonical := bloodMCPCallTool(t, p, "stow_checkpoint_diff", map[string]any{"from_id": first, "to_id": cp["id"]})
	alias := bloodMCPCallTool(t, p, "stow_checkpoint_diff", map[string]any{"from": first, "to": cp["id"]})
	bloodCheck(t, reflect.DeepEqual(canonical, alias), "diff aliases changed result")
}

func TestBloodMCPWorkspaceEncodedArguments(t *testing.T) {
	endpoint, registry := workspaceEditorEndpoint(t, map[string]string{editorNote: "before"})
	const prefix = `{"path":"docs/note.txt","request_key":"boundary","replace":true,"text":"`
	const suffix = `"}`
	const room = (256 << 10) - len(prefix) - len(suffix)
	// Same decoded bytes, one extra space inside the oversized arguments.
	text := strings.Repeat(`\u0061`, room/6) + strings.Repeat("a", room%6)
	args := prefix + text + suffix
	_, large := workspacePost(t, endpoint, workspaceSavePrefix+args[:len(args)-1]+` }}}`)
	checkWorkspaceNote(t, registry, "before")
	bloodCheck(t, bloodMCPErrorCode(large) == "payload_too_large", "missing argument size refusal: %v", large)
	_, exact := workspacePost(t, endpoint, workspaceSavePrefix+args+`}}`)
	bloodCheck(t, exact["outcome"] == "committed", "exact argument limit refused: %v", exact)
	checkWorkspaceNote(t, registry, strings.Repeat("a", room/6+room%6))
}

func TestBloodMCPWorkspaceEncodedResults(t *testing.T) {
	control := strings.Repeat("\x01", 24000)
	endpoint, registry := workspaceEditorEndpoint(t, map[string]string{editorNote: control, "docs/large": strings.Repeat("x", 100<<10)}, "--max-file-bytes", "131072")
	const read = `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"stow_workspace_file_read_for_save","arguments":{"path":"`
	_, large := workspacePost(t, endpoint, read+`docs/large"}}}`)
	bloodCheck(t, bloodMCPErrorCode(large) == "response_too_large", "oversized observation was not refused")
	files, err := filepath.Glob(filepath.Join(registry, "mcp-observations", "*.json"))
	bloodMust(t, err, "list observations")
	bloodCheck(t, len(files) == 0, "refusal leaked observations: %v", files)
	// Optional text fits once, but exceeds the budget with both MCP copies.
	_, view := workspacePost(t, endpoint, read+editorNote+`"}}}`)
	token, _ := view["observation_token"].(string)
	_, hasText := view["text"]
	bloodCheck(t, !hasText && token != "" && view["data_base64"] == base64.StdEncoding.EncodeToString([]byte(control)), "expected complete base64 and token without optional text")
}

func TestBloodMCPWorkspaceScopedContinuation(t *testing.T) {
	files := map[string]string{"docs/allowed/note": "ok"}
	for i := 0; i < 101; i++ {
		files[fmt.Sprintf("docs/entry-%03d", i)] = "data"
	}
	registry, wid := prepareBloodWorkspaceFiles(t, files)
	wide := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	defer wide.close(t)
	narrow := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only", "--read-root", "docs/allowed")
	defer narrow.close(t)
	base := "stow://workspaces/" + wid + "/"
	var first struct {
		Page struct {
			Next string `json:"next_uri"`
		}
	}
	bloodMust(t, json.Unmarshal([]byte(bloodResourceText(t, wide.session, base+"tree-pages/v1/ZG9jcw")), &first), "decode directory page")
	bloodCheck(t, first.Page.Next != "", "missing continuation")
	bloodResourceText(t, wide.session, first.Page.Next)
	if _, err := narrow.session.ReadResource(narrow.ctx, &mcp.ReadResourceParams{URI: first.Page.Next}); err == nil {
		t.Error("continued outside read roots")
	}
	work := filepath.Join(filepath.Dir(registry), "work")
	bloodMust(t, os.Symlink(work, filepath.Join(work, "docs/allowed/link")), "make link")
	for _, tc := range []struct{ route, path string }{{"files/", "docs/allowed/link/docs/entry-000"}, {"tree/", "docs/allowed/link"}, {"tree-pages/v1/", "docs/allowed/link"}} {
		uri := base + tc.route + base64.RawURLEncoding.EncodeToString([]byte(tc.path))
		if _, err := narrow.session.ReadResource(narrow.ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Errorf("followed link on %s", tc.route)
		}
	}
}

func TestBloodMCPWorkspaceReadSelectors(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "ok", "docs/big.txt": strings.Repeat("x", 65537)})
	for _, root := range []string{"missing", "docs/note.txt", "../docs"} {
		if _, err := runBloodWorkspaceCLI(t, "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--read-root", root); err == nil {
			t.Errorf("accepted read root %q", root)
		}
	}
	args := []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0", "--workspace-files", "--read-root", "docs", "--workspace-edit", "--write-root", "docs", "--coordination", "host_quiesced", "--max-file-bytes", "131072"}
	endpoint := startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), args)
	uri := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte(editorNote))
	const read = `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{`
	for _, extra := range []string{`"uri":42,`, `"ur\u0069":"` + uri + `",`} {
		out := postObjectRPC(t, endpoint, read+extra+`"uri":"`+uri+`"}}`, http.StatusOK)
		bloodCheck(t, strings.Contains(string(out), `"error"`) && !strings.Contains(string(out), `"contents"`), "malformed resource read returned data")
	}
	out := postObjectRPC(t, endpoint, read+`"ur\u0069":"`+uri+`"}}`, http.StatusOK)
	bloodCheck(t, strings.Contains(string(out), `"text":"ok"`), "escaped selector failed")
	// A larger editor body grant does not raise the preview limit.
	big := "stow://workspaces/" + wid + "/files/" + base64.RawURLEncoding.EncodeToString([]byte("docs/big.txt"))
	out = postObjectRPC(t, endpoint, read+`"uri":"`+big+`"}}`, http.StatusOK)
	bloodCheck(t, strings.Contains(string(out), `"error"`), "editor limit widened file resources")
}

func TestBloodMCPWorkspaceCaptureArgumentLimit(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	endpoint := startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0"})
	const call = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"stow_checkpoint_create","arguments":`
	const key = `{"request_key":"capture"}`
	_, over := workspacePost(t, endpoint, call+key[:len(key)-1]+strings.Repeat(" ", (256<<10)-len(key)+1)+`}}}`)
	bloodCheck(t, bloodMCPErrorCode(over) == "payload_too_large", "oversize capture accepted")
	_, valid := workspacePost(t, endpoint, call+key+`}}`)
	bloodCheck(t, valid["capture"].(map[string]any)["replayed"] == false, "oversize capture consumed key")
}

func TestBloodMCPWorkspaceSavedTerminalPaths(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	out, err := readerCommand(t, registry, wid, id, strings.Repeat(" ", (4<<20)+1)+"\n")
	bloodCheck(t, err != nil && len(out) == 0, "oversized frame returned data or succeeded")
	readerLeaseCheck(t, registry, wid, id, false)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--resources-only", "--checkpoint-id", id, "--http-addr", "127.0.0.1:0")
	cmd.Env = envWithout("STOW_MCP_TOKEN")
	stdout, err := cmd.StdoutPipe()
	bloodMust(t, err, "stdout")
	bloodMust(t, cmd.Start(), "start HTTP reader")
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	bloodMust(t, err, "HTTP readiness")
	endpoint, ok := strings.CutPrefix(strings.TrimSpace(line), "mcp http listening on http://127.0.0.1:")
	bloodCheck(t, ok, "unexpected HTTP listener")
	p := connectBloodHTTPSession(t, "http://127.0.0.1:"+endpoint)
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/files/bm90ZS50eHQ"
	bloodCheck(t, bloodCheckpointRead(t, p, uri) == "saved", "HTTP checkpoint data")
	bloodMust(t, p.session.Close(), "close HTTP client")
	readerLeaseCheck(t, registry, wid, id, true)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	readerLeaseCheck(t, registry, wid, id, false)
}

func TestBloodMCPWorkspaceStdioNotification(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	const capture = `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"stow_checkpoint_create","arguments":{"request_key":"capture"}}}`
	cmd := exec.CommandContext(t.Context(), os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s")
	cmd.Stdin = strings.NewReader(capture + "\n" + strings.Replace(capture, `"method"`, `"id":"call","method"`, 1) + "\n")
	out, err := cmd.Output()
	bloodMust(t, err, "capture after notification")
	bloodCheck(t, json.Valid(out) && strings.Contains(string(out), `"id":"call"`) && strings.Contains(string(out), `"replayed":false`), "notification produced output or consumed the capture key")
}

func TestBloodMCPWorkspaceCommittedLimit(t *testing.T) {
	path := "docs/" + strings.Repeat("long", 48)
	endpoint, registry := workspaceEditorEndpoint(t, map[string]string{path: "before"})
	args := `{"path":"` + path + `","request_key":"large-response","text":"after","replace":true}}}`
	// The largest accepted correlation ID leaves only the refusal reserve.
	id := `"` + strings.Repeat("z", (256<<10)-1024-2) + `"`
	got, reply := workspacePost(t, endpoint, strings.Replace(workspaceSavePrefix, `"id":7`, `"id":`+id, 1)+args)
	bloodCheck(t, got == id && reply["outcome"] == "committed" && bloodMCPErrorCode(reply) == "response_too_large", "lost commit outcome")
	_, again := workspacePost(t, endpoint, workspaceSavePrefix+args)
	bloodCheck(t, again["outcome"] == "committed" && again["replayed"] == true, "missing durable replay")
	data, err := os.ReadFile(filepath.Join(filepath.Dir(registry), "work", path))
	bloodMust(t, err, "read committed data")
	bloodCheck(t, string(data) == "after", "incorrect committed data")
}

func TestBloodMCPWorkspaceClosedOutput(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--resources-only", "--checkpoint-id", id)
	in, err := cmd.StdinPipe()
	bloodMust(t, err, "stdin")
	defer in.Close()
	out, err := cmd.StdoutPipe()
	bloodMust(t, err, "stdout")
	bloodMust(t, cmd.Start(), "start reader")
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	_, err = fmt.Fprintln(in, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	bloodMust(t, err, "send ping")
	line, err := bufio.NewReader(out).ReadString('\n')
	bloodMust(t, err, "read ping")
	bloodCheck(t, strings.Contains(line, `"result"`), "reader not ready")
	readerLeaseCheck(t, registry, wid, id, true)
	// No EOF and no further input: an idle reader must notice stdout going away.
	bloodMust(t, out.Close(), "close stdout")
	err = cmd.Wait()
	bloodMust(t, ctx.Err(), "reader ignored closed output")
	bloodMust(t, err, "closed-output shutdown")
	readerLeaseCheck(t, registry, wid, id, false)
}
