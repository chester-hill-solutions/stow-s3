package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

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
