//go:build darwin || linux

package bloodapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Apply the limit only in a disposable child. Exec preserves the PID, so
// the parent kills Blood itself. An oversized stage fails with EFBIG instead
// of terminating the writer with SIGXFSZ.
func TestBloodEditorKillHelperProcess(t *testing.T) {
	value := os.Getenv("STOW_EDITOR_KILL_LIMIT")
	if value == "" {
		return
	}
	limit, err := strconv.ParseUint(value, 10, 64)
	bloodMust(t, err, "file limit")
	signal.Ignore(syscall.SIGXFSZ)
	bloodMust(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit}), "set file limit")
	bin := os.Getenv("STOW_BLOOD_APP")
	args := []string{bin, "mcp", "--registry-dir", os.Getenv("STOW_EDITOR_KILL_REGISTRY"), "--workspace-id", os.Getenv("STOW_EDITOR_KILL_ID"), "--timeout", "10s"}
	bloodMust(t, syscall.Exec(bin, append(args, editorFlags...), os.Environ()), "exec editor")
}

func editorKillRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	bloodMust(t, err, path)
	return data
}

func editorKillReceipt(registry string) string {
	return filepath.Join(filepath.Dir(registry), "work", ".stow", "file-saves", "receipts", fmt.Sprintf("%x.json", sha256.Sum256([]byte("kill"))))
}

func editorKillSave(text string) map[string]any {
	return map[string]any{"path": editorNote, "request_key": "kill", "text": text, "replace": true}
}

// Put an acknowledged generation on this same path before the interrupted
// save. Its receipt must remain addressable even behind an unknown intent.
func editorKillBaseline(t *testing.T, text string) (string, string, map[string]any) {
	t.Helper()
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{editorNote: "initial"})
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	defer p.close(t)
	save := editorKillSave(text)
	save["request_key"] = "ack"
	ack := bloodMCPCallTool(t, p, "stow_workspace_file_save", save)
	bloodCheck(t, ack["outcome"] == "committed" && ack["generation"] != nil, "missing acknowledgement: %v", ack)
	return registry, wid, ack
}

type editorCut struct {
	name, phase, before, text, outcome string
	limit                              int
}

func (cut editorCut) checkEvidence(t *testing.T, path string) ([]byte, string) {
	t.Helper()
	raw := editorKillRead(t, path)
	var record struct {
		Phase string
		Plan  struct {
			Generation string `json:"version_id"`
		} `json:"planned_entry"`
	}
	bloodMust(t, json.Unmarshal(raw, &record), "decode evidence")
	gen := record.Plan.Generation
	bloodCheck(t, record.Phase == cut.phase && gen != "", "unexpected cut: %+v", record)
	return raw, gen
}

func (cut editorCut) checkRecovery(t *testing.T, registry, wid, gen string, ack map[string]any) {
	t.Helper()
	flags := editorFlags
	if cut.name != "terminal" {
		for _, cmd := range []string{"resume", "checkpoint", "destroy"} {
			bloodRunWorkspaceFail(t, "workspace", cmd, "--registry-dir", registry, "--id", wid)
		}
		flags = append(editorFlags, "--recover-file-saves")
	}
	p := connectBloodWorkspaceMCP(t, registry, wid, flags...)
	defer p.close(t)
	prior := bloodMCPCallTool(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "ack"})
	ack["replayed"] = true
	bloodCheck(t, reflect.DeepEqual(prior, ack), "lost acknowledged save: got %v, want %v", prior, ack)
	resolve := bloodMCPRawCall(t, p, "stow_workspace_file_resolve_save", map[string]any{"path": editorNote, "request_key": "kill"})
	replay := bloodMCPRawCall(t, p, "stow_workspace_file_save", editorKillSave(cut.text))
	for _, reply := range []*mcp.CallToolResult{resolve, replay} {
		result := toolResultText(reply)
		bloodCheck(t, reply.IsError == (cut.outcome != "committed"), "wrong outcome flag: %s", result)
		bloodCheck(t, strings.Contains(result, `"outcome":"`+cut.outcome+`"`), "resolution: %s", result)
		if cut.outcome == "committed" {
			bloodCheck(t, strings.Contains(result, gen) && strings.Contains(result, `"replayed":true`), "wrong generation: %s", result)
		}
	}
	if cut.outcome == "unknown" {
		next := editorKillSave("must not publish")
		next["request_key"] = "different"
		blocked := bloodMCPRawCall(t, p, "stow_workspace_file_save", next)
		bloodCheck(t, blocked.IsError && strings.Contains(toolResultText(blocked), `"outcome":"unknown"`), "admitted another save: %s", toolResultText(blocked))
	}
}

// Measure the v1 wire lengths using an independent successful save. The
// prepared phase is two bytes shorter than publishing; proof adds device
// and inode fields of variable width. Never rewrite a journal to make a cut.
func TestBloodEditorKillBoundaries(t *testing.T) {
	registry, wid, _ := editorKillBaseline(t, "before")
	p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
	bloodMCPCallTool(t, p, "stow_workspace_file_save", editorKillSave("after"))
	p.close(t)
	doc := string(editorKillRead(t, editorKillReceipt(registry)))
	plan, _, hasProof := strings.Cut(doc, `,"published":`)
	proof, _, hasMeta := strings.Cut(doc, `,"meta":`)
	bloodCheck(t, hasProof && hasMeta, "missing calibration evidence")
	prepared := len(plan+"}") + len("prepared") - len("committed")
	published := len(proof+"}") + 32 // spare digits for filesystem IDs

	for _, cut := range []editorCut{
		{"prepared", "prepared", "before", "after", "not_committed", prepared},
		{"publishing", "publishing", "before", strings.Repeat("x", 8192), "unknown", 4096},
		{"bytes", "publishing", "before", "after", "unknown", prepared + 32},
		{"bytes-same", "publishing", "after", "after", "unknown", prepared + 32},
		{"published", "published", "before", "after", "committed", published},
		{"indexed", "published", "before", "after", "committed", published},
		{"terminal", "committed", "before", "after", "committed", 65536},
	} {
		t.Run(cut.name, func(t *testing.T) {
			registry, wid, ack := editorKillBaseline(t, cut.before)
			root := filepath.Join(filepath.Dir(registry), "work")
			file := filepath.Join(root, editorNote)
			index := filepath.Join(root, ".stow", "index.json")
			pending := filepath.Join(root, ".stow", "file-saves", "pending.json")
			receipt := editorKillReceipt(registry)
			if cut.name == "published" {
				// Only the index replacement should exceed the proof limit.
				p := connectBloodWorkspaceMCP(t, registry, wid, editorFlags...)
				for i := range 5 {
					key := fmt.Sprintf("pad-%02d", i)
					path := "docs/" + key + strings.Repeat("x", 200)
					bloodMCPCallTool(t, p, "stow_workspace_file_save", map[string]any{"path": path, "request_key": key, "text": "pad", "replace": true})
				}
				p.close(t)
				bloodCheck(t, len(editorKillRead(t, index)) > cut.limit, "index too small for fault")
			}
			original, err := os.Stat(file)
			bloodMust(t, err, "original")
			oldIndex := editorKillRead(t, index)
			cmd := startEditorKillSave(t, registry, wid, cut.text, cut.limit)
			evidence := pending
			if cut.name == "terminal" {
				evidence = receipt
				registryAbsent(t, pending)
			} else {
				registryAbsent(t, receipt)
			}
			raw, gen := cut.checkEvidence(t, evidence)
			indexed := cut.name == "indexed" || cut.name == "terminal"
			if indexed {
				bloodCheck(t, bytes.Contains(editorKillRead(t, index), []byte(gen)), "missing indexed generation")
			} else {
				bloodCheck(t, bytes.Equal(editorKillRead(t, index), oldIndex), "premature index publication")
			}
			before, err := os.Stat(file)
			bloodMust(t, err, "payload at cut")
			want := cut.text
			untouched := cut.name == "prepared" || cut.name == "publishing"
			if untouched {
				want = cut.before
			}
			bloodCheck(t, os.SameFile(original, before) == untouched, "wrong payload identity at cut")
			checkWorkspaceNote(t, registry, want)
			bloodMust(t, cmd.Process.Kill(), "SIGKILL")
			err = cmd.Wait()
			status := cmd.ProcessState.Sys().(syscall.WaitStatus)
			bloodCheck(t, err != nil && status.Signaled() && status.Signal() == syscall.SIGKILL, "wait: %v", status)
			bloodCheck(t, bytes.Equal(editorKillRead(t, evidence), raw), "lost evidence")
			cut.checkRecovery(t, registry, wid, gen, ack)
			if cut.outcome == "unknown" {
				bloodCheck(t, bytes.Equal(editorKillRead(t, pending), raw), "unproved intent lost")
				registryAbsent(t, receipt)
			} else {
				registryAbsent(t, pending)
				bloodCheck(t, bytes.Contains(editorKillRead(t, receipt), []byte(gen)), "lost terminal generation")
			}
			if cut.outcome == "committed" {
				bloodCheck(t, bytes.Contains(editorKillRead(t, index), []byte(gen)), "index did not recover the committed generation")
			} else {
				bloodCheck(t, bytes.Equal(editorKillRead(t, index), oldIndex), "index changed without proof")
			}
			after, err := os.Stat(file)
			bloodMust(t, err, "recovered payload")
			bloodCheck(t, os.SameFile(before, after) && before.ModTime() == after.ModTime(), "recovery rewrote payload")
			checkWorkspaceNote(t, registry, want)
		})
	}
}

// The first byte of a large JSON-RPC ID is a barrier after dispatch. Leave
// stdout undrained and stdin open until SIGKILL. This exercises process death
// after a staged-write failure or a completed commit, not a torn syscall.
func startEditorKillSave(t *testing.T, registry, wid, text string, limit int) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBloodEditorKillHelperProcess$")
	cmd.Env = append(os.Environ(), "STOW_EDITOR_KILL_REGISTRY="+registry, "STOW_EDITOR_KILL_ID="+wid, "STOW_EDITOR_KILL_LIMIT="+strconv.Itoa(limit))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	bloodMust(t, err, "stdin")
	out, err := cmd.StdoutPipe()
	bloodMust(t, err, "stdout")
	bloodMust(t, cmd.Start(), "start editor")
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	args, err := json.Marshal(editorKillSave(text))
	bloodMust(t, err, "encode save")
	prefix := strings.Replace(workspaceSavePrefix, `"id":7`, `"id":"`+strings.Repeat("k", 200000)+`"`, 1)
	_, err = io.WriteString(in, prefix+string(args)+"}}\n")
	bloodMust(t, err, "send save")
	var first [1]byte
	_, err = io.ReadFull(out, first[:])
	bloodMust(t, err, "wait for dispatch")
	bloodCheck(t, first[0] == '{', "unexpected stdout")
	return cmd
}
