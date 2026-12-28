package bloodapp

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

var editorFlags = []string{"--workspace-files", "--workspace-edit", "--read-root", "docs", "--write-root", "docs", "--coordination", "host_quiesced"}

func TestBloodEditorJournal(t *testing.T) {
	f := startBloodWorkspaceMCPFixture(t, editorFlags...)
	defer func() { f.process.close(t) }()
	path := "docs/note.txt"
	obs := bloodMCPCallTool(t, f.process, "stow_workspace_file_read_for_save", map[string]any{"path": path})
	save := map[string]any{"path": path, "request_key": "first", "text": "A", "observation_token": obs["observation_token"]}
	first := bloodMCPCallTool(t, f.process, "stow_workspace_file_save", save)
	bloodCheck(t, first["outcome"] == "committed", "first: %v", first)
	seen := map[any]bool{first["generation"]: true}
	for i, text := range []string{"A", "B", "A"} {
		next := bloodMCPCallTool(t, f.process, "stow_workspace_file_save", map[string]any{"path": path, "request_key": string(rune('a' + i)), "text": text, "replace": true})
		if seen[next["generation"]] {
			t.Errorf("generation reused: %v", next)
		}
		seen[next["generation"]] = true
	}
	f.process.close(t)
	f.process = connectBloodWorkspaceMCP(t, f.registry, f.wid, editorFlags...)
	replay := bloodMCPCallTool(t, f.process, "stow_workspace_file_save", save)
	bloodCheck(t, replay["replayed"] == true && replay["generation"] == first["generation"], "retry: %v", replay)
	save["text"] = "changed"
	bad := bloodMCPRawCall(t, f.process, "stow_workspace_file_save", save)
	bloodCheck(t, bad.IsError && strings.Contains(toolResultText(bad), "request_conflict"), "changed request: %s", toolResultText(bad))
	resolved := bloodMCPCallTool(t, f.process, "stow_workspace_file_resolve_save", map[string]any{"path": path, "request_key": "first"})
	bloodCheck(t, resolved["generation"] == first["generation"], "lost original: %v", resolved)
}

func TestBloodEditorSession(t *testing.T) {
	f := startBloodWorkspaceMCPFixture(t, editorFlags...)
	for range 64 {
		bloodMCPCallTool(t, f.process, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	}
	f.process.close(t)
	p := connectBloodWorkspaceMCP(t, f.registry, f.wid, editorFlags...)
	defer p.close(t)
	bloodMCPCallTool(t, p, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/note.txt"})
	files, _ := filepath.Glob(filepath.Join(f.registry, "mcp-observations", "*.json"))
	if len(files) != 1 {
		t.Errorf("retained observations: %d", len(files))
	}
	if _, err := os.Stat(filepath.Join(f.registry, "mcp-file-receipts")); !os.IsNotExist(err) {
		t.Fatal("unexpected registry receipts")
	}
}

const editorNote = "docs/note.txt"

func TestBloodEditorQuotaModeAndGoReplay(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: strings.Repeat("x", 128)})
	file := filepath.Join(filepath.Dir(registry), "work", editorNote)
	bloodMust(t, os.Chmod(file, 0640), "chmod")
	record := filepath.Join(registry, wid+".json")
	raw, err := os.ReadFile(record)
	bloodMust(t, err, "registry")
	var doc map[string]json.RawMessage
	bloodMust(t, json.Unmarshal(raw, &doc), "decode")
	doc["max_bytes"] = json.RawMessage("128")
	raw, err = json.Marshal(doc)
	bloodMust(t, err, "marshal")
	bloodMust(t, os.WriteFile(record, raw, 0600), "cap")
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	req := map[string]any{"path": editorNote, "request_key": "key&1", "text": strings.Repeat("a", 129), "replace": true}
	over := bloodMCPRawCall(t, p, "stow_workspace_file_save", req)
	bloodCheck(t, over.IsError && strings.Contains(toolResultText(over), "quota_exceeded"), "quota: %s", toolResultText(over))
	data, err := os.ReadFile(file)
	bloodMust(t, err, "quota file")
	bloodCheck(t, string(data) == strings.Repeat("x", 128), "quota mutated file")
	req["text"] = "after"
	result := bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
	p.close(t)
	st, err := os.Stat(file)
	bloodMust(t, err, "stat")
	bloodCheck(t, st.Mode().Perm() == 0640, "mode: %v", st.Mode())
	owner, err := stow.ResumeWorkspaceForFileRecovery(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	bloodMust(t, err, "Go recovery")
	defer owner.Close()
	editor, err := owner.OpenFileEditor(stow.WorkspaceEditOptions{Coordination: "host_quiesced", ReadRoots: []string{"docs"}, WriteRoots: []string{"docs"}})
	bloodMust(t, err, "Go editor")
	defer editor.Close()
	got, err := editor.SaveFile(t.Context(), stow.WorkspaceFileSaveRequest{Path: editorNote, RequestKey: "key&1", Replace: true, Data: []byte("after")})
	bloodMust(t, err, "Go replay")
	bloodCheck(t, got.Replayed && got.Generation == result["generation"], "Go replay=%+v", got)
}

// Drop a committed reply before writing headers. Both the editor and mirror
// must reconcile an uncertain result after the connection closes.
func bloodDropReply(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	_ = conn.Close()
}

func dropEditorReply(t *testing.T, endpoint string) (*httptest.Server, <-chan map[string]any) {
	t.Helper()
	// Capture the server's complete response as an independent witness, then
	// break the client connection before it receives even the HTTP status.
	dropped := make(chan map[string]any, 1)
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		save, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		save.Header = r.Header
		save.ContentLength = r.ContentLength
		resp, err := http.DefaultClient.Do(save)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		var reply struct {
			Result struct{ StructuredContent map[string]any }
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
		if err != nil || len(body) > 256<<10 || resp.StatusCode != http.StatusOK {
			t.Errorf("upstream response: %s, %d bytes, %v", resp.Status, len(body), err)
			return
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Error(err)
			return
		}
		dropped <- reply.Result.StructuredContent
		bloodDropReply(t, w)
	}))
	return link, dropped
}

func TestBloodEditorHTTPReplay(t *testing.T) {
	endpoint, registry := workspaceEditorEndpoint(t, map[string]string{editorNote: "before"})
	link, dropped := dropEditorReply(t, endpoint)
	defer link.Close()
	session := connectBloodHTTPSession(t, endpoint)
	defer session.session.Close()
	obs := bloodMCPCallTool(t, session, "stow_workspace_file_read_for_save", map[string]any{"path": editorNote})
	req := map[string]any{"path": editorNote, "request_key": "lost", "text": "after", "observation_token": obs["observation_token"]}
	args, err := json.Marshal(req)
	bloodMust(t, err, "save arguments")
	client := link.Client()
	client.Timeout = 10 * time.Second
	resp, err := client.Post(link.URL, "application/json", strings.NewReader(workspaceSavePrefix+string(args)+"}}"))
	if resp != nil {
		resp.Body.Close()
		t.Fatalf("reply escaped: %s", resp.Status)
	}
	bloodCheck(t, errors.Is(err, io.EOF), "expected dropped connection: %v", err)
	var first map[string]any
	select {
	case first = <-dropped:
	default:
		t.Fatal("connection failed before the server responded")
	}
	bloodCheck(t, first["outcome"] == "committed" && first["generation"] != nil && first["replayed"] != true, "missing original receipt: %v", first)
	checkWorkspaceNote(t, registry, "after")
	p := connectBloodHTTPSession(t, endpoint)
	defer p.session.Close()
	// An acknowledged intervening save must survive both resolution and retry.
	later := bloodMCPCallTool(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "later", "text": "later", "replace": true})
	bloodCheck(t, later["outcome"] == "committed" && later["generation"] != first["generation"], "later save: %v", later)
	file := filepath.Join(filepath.Dir(registry), "work", editorNote)
	before, err := os.Stat(file)
	bloodMust(t, err, "acknowledged file")
	first["replayed"] = true
	resolved := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "lost"})
	bloodCheck(t, reflect.DeepEqual(resolved, first), "resolution: %v, want %v", resolved, first)
	req["text"] = "changed"
	conflict := bloodMCPRawCall(t, p, "stow_workspace_file_save", req)
	bloodCheck(t, conflict.IsError && strings.Contains(toolResultText(conflict), "request_conflict"), "changed request: %s", toolResultText(conflict))
	req["text"] = "after"
	replay := bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
	bloodCheck(t, reflect.DeepEqual(replay, first), "retry: %v, want %v", replay, first)
	checkWorkspaceNote(t, registry, "later")
	after, err := os.Stat(file)
	bloodMust(t, err, "file after retry")
	bloodCheck(t, os.SameFile(before, after), "retry replaced acknowledged file")
	denied := bloodMCPRawCall(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": "private/file", "request_key": "lost"})
	bloodCheck(t, denied.IsError && strings.Contains(toolResultText(denied), `"outcome":"unknown"`) && strings.Contains(toolResultText(denied), "unavailable"), "scope: %s", toolResultText(denied))
}

func interruptEditorSave(t *testing.T, phase string) (registry, wid, file, pendingPath, generation string) {
	t.Helper()
	registry, wid = prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	root := filepath.Join(filepath.Dir(registry), "work")
	file = filepath.Join(root, editorNote)
	index := filepath.Join(root, ".stow", "index.json")
	pre, err := os.ReadFile(index)
	bloodMust(t, err, "index")
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)

	first := bloodMCPCallTool(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "lost", "text": "after", "replace": true})
	p.close(t)
	marker := filepath.Join(root, ".stow", "file-saves")
	files, err := filepath.Glob(filepath.Join(marker, "receipts", "*.json"))
	bloodMust(t, err, "receipts")
	bloodCheck(t, len(files) == 1, "receipts: %v", files)
	raw, err := os.ReadFile(files[0])
	bloodMust(t, err, "receipt")
	// Recreate the exact durable cut from a real record, preserving both
	// identity and field order. Publishing deliberately has matching bytes.
	pending, _, _ := strings.Cut(string(raw), `,"meta":`)
	state := "published"
	if phase == "publishing" || phase == "prepared" {
		state = phase
		pending, _, _ = strings.Cut(pending, `,"published":`)
		pending = regexp.MustCompile(`"modified":"[^"]+"`).ReplaceAllString(pending, `"modified":"0001-01-01T00:00:00Z"`)
	}
	pending = strings.Replace(pending, `"phase":"committed"`, `"phase":"`+state+`"`, 1) + "}"
	if phase != "terminal" {
		bloodMust(t, os.Remove(files[0]), "interrupt terminal")
	}
	if phase != "indexed" && phase != "terminal" {
		bloodMust(t, os.WriteFile(index, pre, 0600), "interrupt index")
	}
	if phase == "prepared" {
		bloodMust(t, os.WriteFile(file, []byte("before"), 0600), "restore preimage")
	}
	if phase == "different-file" {
		bloodMust(t, os.Rename(file, file+".old"), "displace")
		bloodMust(t, os.WriteFile(file, []byte("after"), 0644), "different identity")
	}
	pendingPath = filepath.Join(marker, "pending.json")
	bloodMust(t, os.WriteFile(pendingPath, []byte(resealWorkspaceFileSaveReceipt(t, pending)), 0600), "pending")

	return registry, wid, file, pendingPath, first["generation"].(string)
}

func TestBloodEditorRecovery(t *testing.T) {
	for _, phase := range []string{"prepared", "publishing", "published", "indexed", "terminal", "different-file"} {
		t.Run(phase, func(t *testing.T) {
			registry, wid, file, pendingPath, generation := interruptEditorSave(t, phase)
			before, err := os.Stat(file)
			bloodMust(t, err, "before")
			for _, cmd := range []string{"resume", "serve", "checkpoint", "destroy"} {
				bloodRunWorkspaceFail(t, "workspace", cmd, "--id", wid, "--registry-dir", registry)
			}
			p := connectBloodWorkspaceMCP(t, registry, wid, append(editorFlags, "--recover-file-saves")...)
			defer p.close(t)
			got := bloodMCPRawCall(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "lost"})
			text := toolResultText(got)
			unknown := phase == "publishing" || phase == "different-file"
			switch {
			case unknown:
				bloodCheck(t, got.IsError && strings.Contains(text, `"outcome":"unknown"`), "unproved: %s", text)
			case phase == "prepared":
				bloodCheck(t, got.IsError && strings.Contains(text, `"outcome":"not_committed"`), "prepared: %s", text)
			default:
				bloodCheck(t, !got.IsError && strings.Contains(text, generation), "recovered: %s", text)
			}
			_, err = os.Stat(pendingPath)
			bloodCheck(t, unknown == (err == nil), "pending: %v", err)
			after, err := os.Stat(file)
			bloodMust(t, err, "after")
			bloodCheck(t, os.SameFile(before, after) && before.ModTime() == after.ModTime(), "recovery rewrote payload")
		})
	}
}

func TestBloodEditorIsolation(t *testing.T) {
	reg, a := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "A"})
	other, b := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "B"})
	bloodMust(t, os.Rename(filepath.Join(other, b+".json"), filepath.Join(reg, b+".json")), "share registry")
	req := map[string]any{"path": editorNote, "request_key": "same", "replace": true}
	generations := map[string]any{}
	for _, wid := range []string{a, b} {
		p := connectBloodWorkspaceMCP(t, reg, wid, editorFlags...)
		req["text"] = wid
		save := bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
		generations[wid] = save["generation"]
		p.close(t)
	}
	for _, wid := range []string{a, b} {
		p := connectBloodWorkspaceMCP(t, reg, wid, editorFlags...)
		got := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "same"})
		p.close(t)
		bloodCheck(t, got["generation"] == generations[wid], "foreign replay: %v", got)
	}
}

func TestBloodEditorJournalCapacity(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	req := map[string]any{"path": editorNote, "request_key": "first", "text": "A", "replace": true}
	first := bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
	p.close(t)
	root := filepath.Join(filepath.Dir(registry), "work")
	receipts := filepath.Join(root, ".stow", "file-saves", "receipts")
	files, err := os.ReadDir(receipts)
	bloodMust(t, err, "list receipts")
	raw, err := os.ReadFile(filepath.Join(receipts, files[0].Name()))
	bloodMust(t, err, "receipt")
	var r struct {
		Journal string `json:"journal_id"`
		Digest  string `json:"payload_digest"`
		Meaning string `json:"meaning"`
	}
	bloodMust(t, json.Unmarshal(raw, &r), "decode receipt")
	// Fill the remaining slots with valid aborted plans. No payload or index
	// rewrite is needed to exercise a full reload and admission of request 1025.
	template, _, _ := strings.Cut(string(raw), `,"published":`)
	template = strings.Replace(template, `"phase":"committed"`, `"phase":"not_committed"`, 1) + "}"
	template = regexp.MustCompile(`"modified":"[^"]+"`).ReplaceAllString(template, `"modified":"0001-01-01T00:00:00Z"`)
	for i := 1; i < 1024; i++ {
		key := fmt.Sprintf("aborted-%d", i)
		meaning := fmt.Sprintf(`{"version":1,"workspace_id":%q,"journal_id":%q,"bucket":"workspace","path":"docs/note.txt","request_key":%q,"operation":"save-file-v1","replace":true,"basis_token_digest":"","payload_digest":%q,"payload_size":1,"preservation":"preserve-indexed-metadata-mode-checksum-v1"}`, wid, r.Journal, key, r.Digest)
		doc := strings.NewReplacer(`"first"`, `"`+key+`"`, r.Meaning, fmt.Sprintf("%x", sha256.Sum256([]byte(meaning))), first["generation"].(string), fmt.Sprintf("%032x", i)).Replace(template)
		file := filepath.Join(receipts, fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
		bloodMust(t, os.WriteFile(file, []byte(resealWorkspaceFileSaveReceipt(t, doc)), 0600), "seed receipt")
	}
	p = connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	denied := bloodMCPRawCall(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "1025", "text": "B", "replace": true})
	bloodCheck(t, denied.IsError && strings.Contains(toolResultText(denied), "retention_full"), "capacity: %s", toolResultText(denied))
	replay := bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
	bloodCheck(t, replay["replayed"] == true && replay["generation"] == first["generation"], "full replay: %v", replay)
	after, err := os.ReadFile(filepath.Join(root, editorNote))
	bloodMust(t, err, "payload")
	bloodCheck(t, string(after) == "A", "rewrote payload")
}

func TestBloodEditorRechecksReceiptAccess(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	req := map[string]any{"path": editorNote, "request_key": "same"}
	first := bloodMCPCallTool(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "same", "replace": true, "text": "A"})
	generation := first["generation"].(string)
	refuse := func() {
		t.Helper()
		result := bloodMCPRawCall(t, p, "stow_workspace_file_resolve_save", req)
		bloodCheck(t, result.IsError && strings.Contains(toolResultText(result), `"outcome":"unknown"`) && !strings.Contains(toolResultText(result), generation), "receipt leaked: %s", toolResultText(result))
	}
	root := filepath.Join(filepath.Dir(registry), "work")
	identity := filepath.Join(root, ".stow", "file-saves", "identity.json")
	alias := filepath.Join(registry, "alias")
	bloodMust(t, os.Link(identity, alias), "alias identity")
	refuse()
	bloodMust(t, os.Remove(alias), "remove alias")
	bloodMust(t, os.Rename(identity, alias), "move identity")
	bloodMust(t, os.Symlink(alias, identity), "link identity")
	refuse()
	bloodMust(t, os.Remove(identity), "remove symlink")
	bloodMust(t, os.Rename(alias, identity), "restore identity")
	got := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", req)
	bloodCheck(t, got["generation"] == generation, "restored: %v", got)
	lock, err := workspace.AcquireCapture(registry, wid)
	bloodMust(t, err, "capture")
	refuse()
	bloodMust(t, lock.Release(), "release capture")
	slots := filepath.Join(registry, ".stow", "mcp-locks")
	bloodMust(t, os.Rename(slots, slots+".saved"), "move active slots")
	bloodMust(t, os.WriteFile(slots, nil, 0600), "block active slots")
	refuse()
	bloodMust(t, os.Remove(slots), "remove slot obstruction")
	bloodMust(t, os.Rename(slots+".saved", slots), "restore active slots")

}

func TestBloodEditorPendingCleanupFailure(t *testing.T) {
	registry, wid, file, pending, generation := interruptEditorSave(t, "terminal")
	dir := filepath.Dir(pending)
	bloodMust(t, os.Chmod(dir, 0500), "deny pending removal")
	t.Cleanup(func() { bloodMust(t, os.Chmod(dir, 0700), "restore journal access") })
	probe := filepath.Join(dir, "permission-probe")
	if err := os.WriteFile(probe, nil, 0600); err == nil {
		bloodMust(t, os.Remove(probe), "remove probe")
		t.Skip("process can write to read-only directories")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	p := connectBloodWorkspaceMCP(t, registry, wid, append(editorFlags, "--recover-file-saves")...)
	defer p.close(t)
	resolve := func() {
		t.Helper()
		result := bloodMCPRawCall(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "lost"})
		var body struct {
			Outcome, Generation string
			Replayed            bool
		}
		bloodMust(t, json.Unmarshal([]byte(toolResultText(result)), &body), "decode terminal")
		bloodCheck(t, body.Outcome == "committed" && body.Generation == generation && body.Replayed, "lost known outcome: %+v", body)
	}
	resolve()
	_, err := os.Stat(pending)
	bloodMust(t, err, "pending barrier")
	newSave := bloodMCPRawCall(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "another", "text": "unsafe", "replace": true})
	bloodCheck(t, newSave.IsError, "new save admitted: %s", toolResultText(newSave))
	bloodMust(t, os.Chmod(dir, 0700), "permit cleanup")
	resolve()
	_, err = os.Stat(pending)
	bloodCheck(t, os.IsNotExist(err), "pending did not clear: %v", err)
	data, err := os.ReadFile(file)
	bloodMust(t, err, "payload")
	bloodCheck(t, string(data) == "after", "payload changed")
}

func TestBloodEditorEncodedObservationLimit(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{
		editorNote:      strings.Repeat("x", 200000),
		"docs/control":  strings.Repeat("\x01", 60000),
		"docs/envelope": strings.Repeat("y", 196608),
	})
	p := connectBloodWorkspaceMCP(t, registry, wid, append(editorFlags, "--max-file-bytes", "262144")...)
	defer p.close(t)
	for _, path := range []string{editorNote, "docs/envelope"} {
		result := bloodMCPRawCall(t, p, "stow_workspace_file_read_for_save", map[string]any{"path": path})
		text := toolResultText(result)
		bloodCheck(t, result.IsError && strings.Contains(text, "response_too_large") && !strings.Contains(text, "observation_token") && len(text) <= 256<<10, "oversize response length %d", len(text))
	}
	files, err := filepath.Glob(filepath.Join(registry, "mcp-observations", "*.json"))
	bloodMust(t, err, "observations")
	bloodCheck(t, len(files) == 0, "issued undisclosed observations: %v", files)
	obs := bloodMCPCallTool(t, p, "stow_workspace_file_read_for_save", map[string]any{"path": "docs/control"})
	_, hasText := obs["text"]
	bloodCheck(t, !hasText && len(obs["data_base64"].(string)) == 80000 && obs["observation_token"] != "", "optional text should be omitted")
}

func TestBloodEditorStaleCaseAlias(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	save := map[string]any{"path": editorNote, "request_key": "original", "text": "A", "replace": true}
	first := bloodMCPCallTool(t, p, "stow_workspace_file_save", save)
	p.close(t)
	file := filepath.Join(filepath.Dir(registry), "work", editorNote)
	bloodMust(t, os.Remove(file), "host delete")
	p = connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	alias := bloodMCPRawCall(t, p, "stow_workspace_file_save", map[string]any{"path": "docs/NOTE.txt", "request_key": "alias", "text": "B", "replace": true})
	bloodCheck(t, alias.IsError, "case alias committed: %s", toolResultText(alias))
	replay := bloodMCPCallTool(t, p, "stow_workspace_file_save", save)
	bloodCheck(t, replay["replayed"] == true && replay["generation"] == first["generation"], "replay lost after delete")
	_, err := os.Stat(file)
	bloodCheck(t, os.IsNotExist(err), "deleted payload reappeared")
	save["request_key"] = "recreate"
	bloodMCPCallTool(t, p, "stow_workspace_file_save", save)
}

func TestBloodEditorRejectsMalformedPreEntry(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "before"})
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	bloodMCPCallTool(t, p, "stow_workspace_file_save", map[string]any{"path": editorNote, "request_key": "first", "text": "A", "replace": true})
	root := filepath.Join(filepath.Dir(registry), "work")
	index := filepath.Join(root, ".stow", "index.json")
	original, err := os.ReadFile(index)
	bloodMust(t, err, "index")
	bad := regexp.MustCompile(`"modified":"[^"]+"`).ReplaceAll(original, []byte(`"modified":"invalid"`))
	bloodCheck(t, string(original) != string(bad), "missing fixture timestamp")
	bloodMust(t, os.WriteFile(index, bad, 0600), "malform timestamp")
	req := map[string]any{"path": editorNote, "request_key": "second", "text": "B", "replace": true}
	denied := bloodMCPRawCall(t, p, "stow_workspace_file_save", req)
	bloodCheck(t, denied.IsError && strings.Contains(toolResultText(denied), `"outcome":"not_committed"`), "malformed index accepted: %s", toolResultText(denied))
	payload, err := os.ReadFile(filepath.Join(root, editorNote))
	bloodMust(t, err, "payload")
	bloodCheck(t, string(payload) == "A", "payload changed")
	marker := filepath.Join(root, ".stow", "file-saves")
	_, err = os.Stat(filepath.Join(marker, "pending.json"))
	bloodCheck(t, os.IsNotExist(err), "unexpected intent")
	files, err := os.ReadDir(filepath.Join(marker, "receipts"))
	bloodMust(t, err, "receipts")
	bloodCheck(t, len(files) == 1, "malformed pre-entry sealed")
	bloodMust(t, os.WriteFile(index, original, 0600), "repair timestamp")
	bloodMCPCallTool(t, p, "stow_workspace_file_save", req)
}
