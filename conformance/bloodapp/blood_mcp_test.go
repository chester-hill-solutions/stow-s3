package bloodapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bloodMCPView map[string]any

type bloodMCPSession struct {
	ctx     context.Context
	session *mcp.ClientSession
	cmd     *exec.Cmd
}

func startBloodMCP(t *testing.T, dir string, extra ...string) *bloodMCPSession {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	args := append([]string{"mcp", "--object-dir", dir, "--bucket", "objects"}, extra...)
	cmd := exec.Command(binary, args...)
	client := mcp.NewClient(&mcp.Implementation{Name: "blood-mcp-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatalf("connect blood mcp: %v", err)
	}
	return &bloodMCPSession{ctx: ctx, session: session, cmd: cmd}
}

func (s *bloodMCPSession) close(t *testing.T) {
	t.Helper()
	if err := s.session.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.cmd.ProcessState == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		_, _ = s.cmd.Process.Wait()
	}
	if s.cmd.ProcessState == nil || !s.cmd.ProcessState.Success() {
		t.Fatalf("blood mcp exit: %v", s.cmd.ProcessState)
	}
}

func (s *bloodMCPSession) call(t *testing.T, name string, args map[string]any, wantErr bool) bloodMCPView {
	t.Helper()
	res, err := s.session.CallTool(s.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("tool %s: %v", name, err)
	}
	if res.IsError != wantErr {
		t.Fatalf("tool %s isError=%v want %v: %+v", name, res.IsError, wantErr, res)
	}
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			var out bloodMCPView
			if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
				t.Fatalf("tool %s result: %v: %q", name, err, text.Text)
			}
			return out
		}
	}
	t.Fatalf("tool %s: no text content", name)
	return nil
}

func bloodMCPObjectView(t *testing.T, view bloodMCPView) map[string]any {
	t.Helper()
	obj, _ := view["object"].(map[string]any)
	if obj == nil {
		t.Fatalf("missing object in %+v", view)
	}
	return obj
}

func bloodMCPErrorCode(view bloodMCPView) string {
	if errObj, ok := view["error"].(map[string]any); ok {
		code, _ := errObj["code"].(string)
		return code
	}
	return ""
}

func bloodMCPInitialSaveSession(t *testing.T, dir string) {
	t.Helper()
	process := startBloodMCP(t, dir, "--create-bucket")
	listed, err := process.session.ListTools(process.ctx, nil)
	if err != nil || len(listed.Tools) != 5 {
		t.Fatalf("tools=%v err=%v", listed, err)
	}
	obs := process.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
	if obs["absent"] != true || obs["observation_token"] == "" {
		t.Fatalf("absence observation=%+v", obs)
	}
	save := map[string]any{
		"key": "report", "data_base64": base64.StdEncoding.EncodeToString([]byte("original")),
		"request_key": "rk-original", "observation_token": obs["observation_token"],
		"content_type": "text/plain", "metadata": map[string]string{"reviewed": "yes"},
	}
	saved := process.call(t, "stow_object_save", save, false)
	if saved["outcome"] != "committed" {
		t.Fatalf("save=%+v", saved)
	}
	replay := process.call(t, "stow_object_save", save, false)
	if replay["outcome"] != "committed" || replay["replayed"] != true {
		t.Fatalf("replay=%+v", replay)
	}
	process.close(t)
}

func bloodMCPReopenAndReplace(t *testing.T, dir string) {
	t.Helper()
	reopened := startBloodMCP(t, dir)
	resolved := reopened.call(t, "stow_object_resolve_save", map[string]any{"key": "report", "request_key": "rk-original"}, false)
	if resolved["outcome"] != "committed" || resolved["replayed"] != true {
		t.Fatalf("resolve after reopen=%+v", resolved)
	}
	original := bloodMCPObjectView(t, resolved)
	if original["size"] != float64(8) || original["content_type"] != "text/plain" {
		t.Fatalf("original metadata=%+v", original)
	}
	metadata, _ := original["metadata"].(map[string]any)
	if metadata["reviewed"] != "yes" {
		t.Fatalf("original metadata map=%+v", original["metadata"])
	}
	currentObs := reopened.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
	current := bloodMCPObjectView(t, currentObs)
	if current["data_base64"] != base64.StdEncoding.EncodeToString([]byte("original")) {
		t.Fatalf("current=%+v", current)
	}
	replace := map[string]any{
		"key": "report", "data_base64": base64.StdEncoding.EncodeToString([]byte("later")),
		"request_key": "rk-later", "replace": true,
	}
	if replaced := reopened.call(t, "stow_object_save", replace, false); replaced["outcome"] != "committed" {
		t.Fatalf("replace=%+v", replaced)
	}
	stale := map[string]any{
		"key": "report", "data_base64": base64.StdEncoding.EncodeToString([]byte("stale")),
		"request_key": "rk-stale", "observation_token": currentObs["observation_token"],
	}
	refused := reopened.call(t, "stow_object_save", stale, true)
	if refused["outcome"] != "not_committed" || bloodMCPErrorCode(refused) != "conflict" {
		t.Fatalf("stale save=%+v", refused)
	}
	again := reopened.call(t, "stow_object_resolve_save", map[string]any{"key": "report", "request_key": "rk-original"}, false)
	if bloodMCPObjectView(t, again)["etag"] != original["etag"] {
		t.Fatalf("old receipt changed: before=%+v after=%+v", original, again)
	}
	latest := reopened.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
	if bloodMCPObjectView(t, latest)["data_base64"] != base64.StdEncoding.EncodeToString([]byte("later")) {
		t.Fatalf("latest=%+v", latest)
	}
	caps := reopened.call(t, "stow_object_capabilities", map[string]any{}, false)
	if caps["capabilities"] == nil {
		t.Fatalf("caps=%+v", caps)
	}
	released := reopened.call(t, "stow_object_release_observation", map[string]any{"observation_token": latest["observation_token"]}, false)
	if released["released"] != true {
		t.Fatalf("release=%+v", released)
	}
	reopened.close(t)
}

func TestBloodMCPObjectLifecycleAndReopen(t *testing.T) {
	dir := t.TempDir()
	bloodMCPInitialSaveSession(t, dir)
	bloodMCPReopenAndReplace(t, dir)
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err != nil {
		t.Fatalf("state not persisted: %v", err)
	}
}

func TestBloodMCPObjectReadOnlyRefusesSave(t *testing.T) {
	dir := t.TempDir()
	process := startBloodMCP(t, dir, "--create-bucket")
	save := map[string]any{
		"key": "report", "data_base64": base64.StdEncoding.EncodeToString([]byte("original")),
		"request_key": "rk-initial", "replace": true,
	}
	if saved := process.call(t, "stow_object_save", save, false); saved["outcome"] != "committed" {
		t.Fatalf("initial save=%+v", saved)
	}
	process.close(t)

	readonly := startBloodMCP(t, dir, "--read-only")
	readonly.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
	denied := map[string]any{
		"key": "report", "data_base64": base64.StdEncoding.EncodeToString([]byte("denied")),
		"request_key": "rk-denied", "replace": true,
	}
	refused := readonly.call(t, "stow_object_save", denied, true)
	if bloodMCPErrorCode(refused) != "denied" || refused["outcome"] != "unknown" {
		t.Fatalf("read-only save=%+v", refused)
	}
	readonly.close(t)

	reopened := startBloodMCP(t, dir)
	read := reopened.call(t, "stow_object_read_for_save", map[string]any{"key": "report"}, false)
	if bloodMCPObjectView(t, read)["data_base64"] != base64.StdEncoding.EncodeToString([]byte("original")) {
		t.Fatalf("read-only save changed body: %+v", read)
	}
	reopened.close(t)
}

func bloodObjectStdio(t *testing.T, dir, input string) ([]byte, error) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "mcp", "--object-dir", dir, "--bucket", "objects", "--create-bucket")
	cmd.Env = envWithout("STOW_")
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	bloodMust(t, ctx.Err(), "object stdio deadline")
	return out, err
}

// Stdio uses newline-delimited JSON. An oversized physical line must fail
// before dispatch, even if its small, valid tool call follows only whitespace.
func TestBloodMCPObjectLineLimit(t *testing.T) {
	dir := t.TempDir()
	run := func(input string) ([]byte, error) { return bloodObjectStdio(t, dir, input) }
	const limit = 1 << 20
	const ping = `{"jsonrpc":"2.0","method":"ping","id":7}`
	const save = `{"jsonrpc":"2.0","method":"tools/call","id":2,"params":{"name":"stow_object_save","arguments":{"key":"k","replace":true,"request_key":"oversized","data_base64":"YQ=="}}}`
	out, err := run("\n" + strings.Repeat(" ", limit-len(ping)) + ping + "\n" + ping + "\n")
	bloodMust(t, err, "exactly full line, then ping")
	bloodCheck(t, strings.Count(string(out), `"id":7`) == 2, "wanted both replies: %.100q", out)
	for _, line := range []string{strings.Repeat(" ", limit+1), strings.Repeat(" ", limit+1-len(save)) + save + "\n"} {
		out, err = run(line)
		bloodCheck(t, err != nil && len(out) == 0, "oversized stdio line: %v %.128q", err, out)
	}
	session := startBloodMCP(t, dir)
	defer session.close(t)
	read := session.call(t, "stow_object_read_for_save", map[string]any{"key": "k"}, false)
	bloodCheck(t, read["absent"] == true, "oversized request wrote an object")
}

func TestBloodMCPObjectOversizedReceipt(t *testing.T) {
	dir := t.TempDir()
	// The receipt fits its 64 KiB budget. Encoding it twice alongside the
	// caller's long ID crosses the tool reply limit. The ID still fits with
	// a minimal result, so clients can correlate and resolve that result.
	id := strings.Repeat("i", 165000)
	call := func(name string, args bloodMCPView, replay bool) {
		t.Helper()
		line, err := json.Marshal(bloodMCPView{
			"jsonrpc": "2.0", "id": id, "method": "tools/call",
			"params": bloodMCPView{"name": name, "arguments": args},
		})
		bloodMust(t, err, "encode call")
		out, err := bloodObjectStdio(t, dir, string(line)+"\n")
		bloodMust(t, err, "run object call")
		bloodCheck(t, len(out) <= (256<<10)+1, "oversized tool response: %d", len(out))
		var reply struct {
			ID     string
			Result struct {
				IsError           bool
				StructuredContent bloodMCPView
				Content           []struct{ Text string }
			}
		}
		bloodMust(t, json.Unmarshal(out, &reply), "decode tool response")
		got := reply.Result.StructuredContent
		bloodCheck(t, reply.ID == id && reply.Result.IsError && len(reply.Result.Content) == 1, "missing correlated refusal")
		bloodCheck(t, bloodMCPErrorCode(got) == "response_too_large" && got["outcome"] == "committed" && got["replayed"] == replay, "lost outcome: %.250v", got)
		var text bloodMCPView
		bloodMust(t, json.Unmarshal([]byte(reply.Result.Content[0].Text), &text), "decode text result")
		bloodCheck(t, reflect.DeepEqual(text, got), "structured result differs from text")
	}
	args := bloodMCPView{"key": "big", "request_key": "known"}
	call("stow_object_save", bloodMCPView{
		"key": "big", "replace": true, "request_key": "known", "content_type": strings.Repeat("a", 51000),
		"data_base64": base64.StdEncoding.EncodeToString(make([]byte, 65536)),
	}, false)
	call("stow_object_resolve_save", args, true)
	session := startBloodMCP(t, dir, "--max-observations", "1")
	defer session.close(t)
	read := session.call(t, "stow_object_read_for_save", map[string]any{"key": "big"}, true)
	bloodCheck(t, bloodMCPErrorCode(read) == "response_too_large", "oversized read: %.200v", read)
	other := session.call(t, "stow_object_read_for_save", map[string]any{"key": "other"}, false)
	bloodCheck(t, other["absent"] == true, "undelivered result consumed a slot")
}

func TestBloodMCPObjectReceiptAdmission(t *testing.T) {
	dir := t.TempDir()
	p := startBloodMCP(t, dir, "--create-bucket")
	defer p.close(t)
	save := bloodMCPView{"key": "too-large", "request_key": "unused", "data_base64": "YQ==", "replace": true, "content_type": strings.Repeat("a", 65536)}
	denied := p.call(t, "stow_object_save", save, true)
	bloodCheck(t, bloodMCPErrorCode(denied) == "retention_full" && denied["outcome"] == "not_committed", "receipt capacity: %.150v", denied)
	read := p.call(t, "stow_object_read_for_save", map[string]any{"key": "too-large"}, false)
	bloodCheck(t, read["absent"] == true, "oversized receipt changed the stored object")
	receipt := p.call(t, "stow_object_resolve_save", map[string]any{"key": "too-large", "request_key": "unused"}, true)
	bloodCheck(t, bloodMCPErrorCode(receipt) == "not_found", "unexpected retained request: %.150v", receipt)
}
