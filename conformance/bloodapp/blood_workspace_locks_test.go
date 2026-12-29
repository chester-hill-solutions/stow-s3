package bloodapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/authority"
	"github.com/chester-hill-solutions/stow-s3/internal/policy"
	"github.com/chester-hill-solutions/stow-s3/internal/policystore"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

func runBloodWorkspaceCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func bloodCheckpointID(t *testing.T, registry, wid string) string {
	t.Helper()
	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	if err != nil {
		t.Fatalf("checkpoint: %v\n%s", err, output)
	}
	var result struct {
		CheckpointID string `json:"checkpoint_id"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil || result.CheckpointID == "" {
		t.Fatalf("checkpoint output=%q err=%v", output, err)
	}
	return result.CheckpointID
}

func TestBloodMCPWorkspaceReaderLeaseBlocksGoDestroy(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	process := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only")
	if err := stow.DestroyRegisteredWorkspace(context.Background(), registry, wid); err == nil {
		t.Fatal("Go destroy succeeded while Blood MCP reader held its attachment")
	}
	process.close(t)
	if err := stow.DestroyRegisteredWorkspace(context.Background(), registry, wid); err != nil {
		t.Fatalf("destroy after Blood MCP reader close: %v", err)
	}
}

func bloodJSONLine(t *testing.T, output string) []byte {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "{") {
			return []byte(trimmed)
		}
	}
	t.Fatalf("no JSON line in output: %s", output)
	return nil
}

func TestBloodWorkspaceCaptureTimeoutCancelsWithoutPublishing(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--request-key", "deadline-test", "--timeout", "1ns")
	if err == nil {
		t.Fatalf("timed-out capture succeeded: %s", output)
	}
	var failed struct {
		Result struct {
			Outcome string `json:"outcome"`
		} `json:"result"`
		Error struct {
			Code    string `json:"code"`
			Phase   string `json:"phase"`
			Outcome string `json:"outcome"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, output), &failed); err != nil {
		t.Fatalf("decode cancelled capture=%s err=%v", output, err)
	}
	if failed.Error.Code != "cancelled" || failed.Error.Phase != "capture" || failed.Error.Outcome != "not_committed" {
		t.Fatalf("cancelled capture error=%+v output=%s", failed.Error, output)
	}
	if entries, err := os.ReadDir(filepath.Join(registry, "checkpoints")); err == nil && len(entries) != 0 {
		t.Fatalf("cancelled capture published checkpoints: %v", entries)
	}
	resolved, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--request-key", "deadline-test", "--resolve", "--timeout", "5s")
	if err != nil {
		t.Fatalf("resolve after cancelled capture: %v\n%s", err, resolved)
	}
	var resolvedView struct {
		Result struct {
			Outcome string `json:"outcome"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, resolved), &resolvedView); err != nil || resolvedView.Result.Outcome != "not_found" {
		t.Fatalf("resolve after cancelled capture=%s err=%v", resolved, err)
	}
}
func TestBloodWorkspaceBarrierHonorsGoFileSaveJournal(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"docs/note.txt": "before"})
	owner, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	bloodMust(t, err, "resume for file save")
	editor, err := owner.OpenFileEditor(stow.WorkspaceEditOptions{Coordination: "host_quiesced", ReadRoots: []string{"docs"}, WriteRoots: []string{"docs"}})
	bloodMust(t, err, "open file editor")
	observed, err := editor.ReadForSave(context.Background(), "docs/note.txt")
	bloodMust(t, err, "observe note")
	_, err = editor.SaveFile(context.Background(), stow.WorkspaceFileSaveRequest{Path: observed.Path, Data: []byte("after"), RequestKey: "barrier-save", ObservationToken: observed.ObservationToken})
	bloodMust(t, err, "Go file save")
	bloodMust(t, editor.Close(), "close editor")
	bloodMust(t, owner.Close(), "close owner")
	bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	receiptDir := filepath.Join(owner.Dir(), ".stow", "file-saves", "receipts")
	receipts, err := os.ReadDir(receiptDir)
	bloodMust(t, err, "read receipts")
	bloodCheck(t, len(receipts) == 1, "receipts=%v", receipts)
	receiptPath := filepath.Join(receiptDir, receipts[0].Name())
	originalReceipt, err := os.ReadFile(receiptPath)
	bloodMust(t, err, "read receipt")
	tampered := strings.Replace(string(originalReceipt), "text/plain", "uext/plain", 1)
	bloodCheck(t, tampered != string(originalReceipt), "receipt did not contain content type: %s", originalReceipt)
	bloodMust(t, os.WriteFile(receiptPath, []byte(tampered), 0o600), "write tampered receipt")
	bloodRunWorkspaceFail(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	resaled := resealWorkspaceFileSaveReceipt(t, strings.ReplaceAll(string(originalReceipt), "docs/note.txt", "docs/../note.txt"))
	bloodMust(t, os.WriteFile(receiptPath, []byte(resaled), 0o600), "write resealed receipt")
	bloodRunWorkspaceFail(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	bloodMust(t, os.WriteFile(receiptPath, originalReceipt, 0o600), "restore receipt")
	bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	pendingPath := filepath.Join(owner.Dir(), ".stow", "file-saves", "pending.json")
	bloodMust(t, os.WriteFile(pendingPath, []byte("{}"), 0o600), "write pending marker")
	bloodRunWorkspaceFailContains(t, "io_failure", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--request-key", "barrier-blocked", "--timeout", "5s")
	bloodCheckNoPublishedCheckpoint(t, registry, wid, "barrier-blocked")
	bloodRunWorkspaceFail(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	bloodMust(t, os.Remove(pendingPath), "remove pending marker")
	bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
}

func bloodCheckNoPublishedCheckpoint(t *testing.T, registry, wid, key string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(registry, "checkpoints"))
	if err != nil {
		return
	}
	for _, entry := range entries {
		data, readErr := os.ReadFile(filepath.Join(registry, "checkpoints", entry.Name(), "manifest.json"))
		if readErr != nil {
			continue
		}
		bloodCheck(t, !(strings.Contains(string(data), wid) && strings.Contains(string(data), key)), "blocked capture published checkpoint: %s", data)
	}
}

func resealWorkspaceFileSaveReceipt(t *testing.T, raw string) string {
	t.Helper()
	const prefix = `{"integrity":"`
	if !strings.HasPrefix(raw, prefix) {
		t.Fatalf("receipt does not start with integrity: %s", raw)
	}
	rest := raw[len(prefix):]
	quote := strings.IndexByte(rest, '"')
	if quote <= 0 {
		t.Fatalf("receipt integrity malformed: %s", raw)
	}
	empty := prefix + `"` + rest[quote+1:]
	sum := sha256.Sum256(append([]byte("stow-workspace-file-save-record-v1\x00"), []byte(empty)...))
	return prefix + hex.EncodeToString(sum[:]) + rest[quote:]
}

func bloodPersistPolicy(t *testing.T, wid string, effect policy.Effect) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	store, err := policystore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var set policy.Set
	set.Revision = "rev-blood-cli"
	set.Add(policy.LocalNamespace, wid, policy.Selector{Kind: policy.KindWorkspace}, effect, authority.WorkspaceCapture)
	record, err := policy.FromSet(set, 0, time.Now(), authority.All())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Persist(record, 0); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBloodWorkspaceCheckpointPolicy(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	denyPath := bloodPersistPolicy(t, wid, policy.Deny)
	bloodRunWorkspaceFailContains(t, "policy in force", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", denyPath)
	entries, err := os.ReadDir(filepath.Join(registry, "checkpoints"))
	bloodCheck(t, err != nil || len(entries) == 0, "denied capture published checkpoints: %v", entries)
	requestPath := bloodPersistPolicy(t, wid, policy.Allow)
	output := bloodRunWorkspaceFailContains(t, "request-backed", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--request-key", "policy-fresh", "--timeout", "5s", "--policy", requestPath)
	bloodCheck(t, !strings.Contains(output, "checkpoint_id"), "request-backed policy refusal exposed checkpoint output: %s", output)
	resolved, err := stow.ResolveCheckpoint(context.Background(), registry, wid, stow.CheckpointRequest{Key: "policy-fresh"})
	bloodCheck(t, err == nil && resolved.Outcome == "not_found", "resolve after policy refusal=%+v err=%v", resolved, err)
	allowPath := bloodPersistPolicy(t, wid, policy.Allow)
	bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", allowPath)
	missingPolicy := filepath.Join(t.TempDir(), "absent-policy.json")
	bloodRunWorkspaceFailContains(t, "no policy revision has been written", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", missingPolicy)
	bloodMust(t, os.WriteFile(allowPath, []byte("{"), 0o600), "corrupt policy")
	bloodRunWorkspaceFailContains(t, "policy record is damaged", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", allowPath)
	revocable := bloodPersistPolicy(t, wid, policy.Allow)
	bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", revocable)
	store, err := policystore.Open(revocable)
	bloodMust(t, err, "open policy store")
	current, err := store.Current()
	bloodMust(t, err, "current policy")
	var revokedSet policy.Set
	revokedSet.Revision = "rev-blood-cli-revoked"
	revokedSet.Add(policy.LocalNamespace, wid, policy.Selector{Kind: policy.KindWorkspace}, policy.Deny, authority.WorkspaceCapture)
	revoked, err := policy.FromSet(revokedSet, current.Sequence, time.Now(), authority.All())
	bloodMust(t, err, "build revoked policy")
	_, err = store.Persist(revoked, current.Sequence)
	bloodMust(t, err, "persist revoked policy")
	bloodRunWorkspaceFailContains(t, "policy in force", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", revocable)
	expiredPath := filepath.Join(t.TempDir(), "expired-policy.json")
	expiredStore, err := policystore.Open(expiredPath)
	bloodMust(t, err, "open expired policy store")
	issued := time.Now().Add(-2 * time.Hour)
	expiredStore.SetClock(func() time.Time { return issued })
	var expiredSet policy.Set
	expiredSet.Revision = "rev-blood-expired"
	expiredSet.Expires = issued.Add(time.Hour)
	expiredSet.Add(policy.LocalNamespace, wid, policy.Selector{Kind: policy.KindWorkspace}, policy.Allow, authority.WorkspaceCapture)
	expiredRecord, err := policy.FromSet(expiredSet, 0, issued, authority.All())
	bloodMust(t, err, "build expired policy")
	_, err = expiredStore.Persist(expiredRecord, 0)
	bloodMust(t, err, "persist expired policy")
	bloodRunWorkspaceFailContains(t, "freshness deadline", "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--policy", expiredPath)
}

func TestBloodWorkspaceSessionLockBlocksDestroyButNotCheckpoint(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	live, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	if err != nil {
		t.Fatalf("Go resume workspace: %v", err)
	}
	if _, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry); err != nil {
		t.Fatalf("Blood checkpoint while Go session live: %v", err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "resume", "--id", wid, "--registry-dir", registry); err == nil || !strings.Contains(output, "live session") {
		t.Fatalf("Blood resume while Go session live: err=%v output=%s", err, output)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err == nil || !strings.Contains(output, "live session") {
		t.Fatalf("Blood destroy while Go session live: err=%v output=%s", err, output)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid); err != nil {
		t.Fatalf("resume after live session close: %v", err)
	}
}

func TestBloodWorkspaceCheckpointToolContention(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	id := bloodCheckpointID(t, registry, wid)
	p := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--checkpoint-id", id)
	defer p.close(t)
	args := map[string]any{"workspace_id": wid, "request_key": "contended"}
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/ranges/v1/bm90ZS50eHQ/0/5"
	readSaved := func() {
		t.Helper()
		got := bloodCheckpointRead(t, p, uri)
		bloodCheck(t, strings.Contains(got, `"text":"hello"`), "lost saved view: %s", got)
	}
	checkBusy := func(lock *workspace.CaptureLock, err error) {
		t.Helper()
		bloodMust(t, err, "hold gate")
		defer lock.Release()
		r := bloodMCPRawCall(t, p, "stow_checkpoint_create", args)
		bloodCheck(t, r.IsError && strings.Contains(toolResultText(r), "unavailable"), "contention: %v", r)
		readSaved()
	}
	checkBusy(workspace.AcquireMutation(registry))
	checkBusy(workspace.AcquireCapture(registry, wid))
	created := bloodMCPCreateCheckpoint(t, p, wid, "contended")
	bloodMCPResolveCheckpoint(t, p, wid, "contended", created)
	readSaved()
	bloodRunWorkspaceFailContains(t, "in use", "workspace", "destroy", "--id", wid, "--registry-dir", registry)
}

func TestBloodWorkspaceReaderAndCheckpointLocksBlockDestroy(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	reader, err := workspace.AcquireReadAttachment(registry, wid)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err == nil || !strings.Contains(output, "in use") {
		t.Fatalf("Blood destroy with Go read attachment: err=%v output=%s", err, output)
	}
	if err := reader.Release(); err != nil {
		t.Fatal(err)
	}
	checkpointID := bloodCheckpointID(t, registry, wid)
	attachment, err := workspace.AcquireCheckpointReadAttachment(registry, checkpointID)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err == nil || !strings.Contains(output, "checkpoint is in use") {
		t.Fatalf("Blood destroy with Go checkpoint attachment: err=%v output=%s", err, output)
	}
	if err := attachment.Release(); err != nil {
		t.Fatal(err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err != nil {
		t.Fatalf("Blood destroy after attachment release: %v\n%s", err, output)
	}
}

func TestBloodWorkspaceDestroyHonorsRecoveryHolds(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	hold, err := stow.AddRecoveryHold(context.Background(), registry, stow.RecoveryHoldRequest{
		ID: "recovery-hold-1", Owner: "host", References: []stow.RecoveryReference{{WorkspaceID: wid}},
	})
	if err != nil {
		t.Fatalf("AddRecoveryHold: %v", err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err == nil || !strings.Contains(output, "retained recovery dependency") {
		t.Fatalf("Blood destroy with recovery hold: err=%v output=%s", err, output)
	}
	if _, err := stow.ReleaseRecoveryHold(context.Background(), registry, hold.ID, hold.Owner); err != nil {
		t.Fatal(err)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err != nil {
		t.Fatalf("Blood destroy after recovery hold release: %v\n%s", err, output)
	}
}

func TestBloodWorkspaceCollectKeepsLiveSession(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	live, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	output, err := runBloodWorkspaceCLI(t, "workspace", "collect", "--registry-dir", registry)
	if err != nil {
		t.Fatalf("collect: %v\n%s", err, output)
	}
	var result struct {
		Results []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("collect output=%q err=%v", output, err)
	}
	found := false
	for _, item := range result.Results {
		if item.ID == wid {
			found = true
			if item.Reason != "in-use" {
				t.Fatalf("live session collect reason=%q, want in-use", item.Reason)
			}
		}
	}
	if !found {
		t.Fatalf("collect omitted live workspace: %s", output)
	}
}
