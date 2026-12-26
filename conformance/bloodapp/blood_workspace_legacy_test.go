package bloodapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

// The manifest retains the workspace modes. The private tree has its own
// convention, which the released Go reader enforces at restore time.
func bloodCheckCheckpointModes(t *testing.T, registry, id string) string {
	t.Helper()
	root := filepath.Join(registry, "checkpoints")
	cp := filepath.Join(root, id)
	info, err := os.Stat(root)
	bloodMust(t, err, "stat checkpoint root")
	bloodCheck(t, info.Mode().Perm() == 0o700, "checkpoint root mode=%#o", info.Mode().Perm())
	err = filepath.WalkDir(cp, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if entry.IsDir() {
			mode = 0o700
		} else if strings.HasPrefix(path, filepath.Join(cp, "files")+string(os.PathSeparator)) {
			mode = 0o400
		}
		bloodCheck(t, entry.IsDir() || info.Mode().IsRegular(), "unexpected checkpoint entry: %s", path)
		bloodCheck(t, info.Mode().Perm() == mode, "%s mode=%#o want %#o", path, info.Mode().Perm(), mode)
		return nil
	})
	bloodMust(t, err, "inspect checkpoint tree")
	legacy := os.Getenv("STOW_BLOOD_LEGACY_APP")
	if legacy == "" {
		return ""
	}
	restored := filepath.Join(t.TempDir(), "legacy-restored")
	output, err := runBloodLegacyWorkspace(t, legacy, t.TempDir(), "workspace", "restore",
		"--checkpoint-id", id, "--registry-dir", registry, "--root", restored)
	bloodCheck(t, err == nil, "0.4.4 restore of %s: %v: %s", id, err, output)
	return restored
}

func TestBloodWorkspaceCheckpointPreservesExistingDestination(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "source"})
	requestKey := "reserved-collision"
	digest := sha256.Sum256([]byte("stow-checkpoint-request-v1\x00" + wid + "\x00" + requestKey))
	cpID := "cp_" + hex.EncodeToString(digest[:])[:24]
	cpDir := filepath.Join(registry, "checkpoints", cpID)
	bloodMust(t, os.MkdirAll(cpDir, 0o700), "seed existing checkpoint directory")
	seed := filepath.Join(cpDir, "files", "preserve.txt")
	bloodMust(t, os.MkdirAll(filepath.Dir(seed), 0o700), "seed checkpoint payload directory")
	want := []byte("pre-existing checkpoint content")
	bloodMust(t, os.WriteFile(seed, want, 0o600), "seed checkpoint payload")
	before := migrationSnapshot(t, cpDir)

	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry,
		"--request-key", requestKey, "--timeout", "5s")
	bloodCheck(t, err != nil, "capture unexpectedly accepted an existing checkpoint destination: %s", output)
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, cpDir)), "refused capture changed the checkpoint")
}

func runBloodLegacyWorkspace(t *testing.T, binary, home string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = append(envWithout("STOW_"), "HOME="+home)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestBloodWorkspaceCheckpointPermissionsAcross044(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	legacy := os.Getenv("STOW_BLOOD_LEGACY_APP")
	if binary == "" || legacy == "" {
		t.Skip("STOW_BLOOD_APP and STOW_BLOOD_LEGACY_APP are required")
	}
	version, err := exec.Command(legacy, "--version").CombinedOutput()
	bloodMust(t, err, "check legacy executable version")
	bloodCheck(t, string(version) == "stow-s3 0.4.4\n", "unexpected legacy executable: %q", version)

	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"nested/note.txt": "mode-sensitive"})
	root := filepath.Join(filepath.Dir(registry), "work")
	bloodMust(t, os.Chmod(filepath.Join(root, "nested", "note.txt"), 0o640), "set source mode")
	bloodMust(t, os.WriteFile(filepath.Join(root, ".env"), []byte("excluded secret"), 0o600), "write excluded env")
	ws, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	bloodMust(t, err, "resume workspace for portable payload")
	_, err = ws.PutObject(t.Context(), ws.Bucket(), "NUL.txt", []byte("portable body"), stow.PutOptions{})
	bloodMust(t, err, "write portable payload")
	bloodMust(t, ws.Close(), "close workspace after portable payload")
	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry,
		"--request-key", "permission-compat", "--timeout", "5s", "--portable")
	bloodMust(t, err, "capture checkpoint with Blood")
	var captured struct {
		Result struct {
			Checkpoint struct {
				ID string `json:"id"`
			} `json:"checkpoint"`
		} `json:"result"`
	}
	bloodMust(t, json.Unmarshal([]byte(output), &captured), "decode Blood checkpoint")
	id := captured.Result.Checkpoint.ID
	bloodCheck(t, id != "", "checkpoint output=%s", output)
	cp := filepath.Join(registry, "checkpoints", id)
	legacyRoot := bloodCheckCheckpointModes(t, registry, id)
	_, err = os.Stat(filepath.Join(cp, "receipt.json"))
	bloodMust(t, err, "locate checkpoint receipt")
	manifest, err := stow.LoadCheckpoint(registry, id)
	bloodMust(t, err, "load Blood checkpoint")
	fileModeOK := false
	for _, file := range manifest.Files {
		if file.Path == "nested/note.txt" && file.Mode == 0o640 {
			fileModeOK = true
		}
		bloodCheck(t, file.Path != ".env", "excluded .env was captured: %+v", manifest.Files)
	}
	bloodCheck(t, fileModeOK, "captured files=%+v", manifest.Files)
	bloodCheck(t, len(manifest.Payloads) == 1 && len(manifest.Objects) >= 1, "portable manifest=%+v", manifest)
	objectPayload := filepath.Join(cp, "objects", filepath.FromSlash(manifest.Payloads[0].Path))
	objectInfo, err := os.Stat(objectPayload)
	bloodMust(t, err, "stat portable object payload")
	bloodCheck(t, objectInfo.Mode().Perm() == 0o600 && manifest.Payloads[0].Mode == 0o600,
		"portable object payload mode=%#o manifest=%#o", objectInfo.Mode().Perm(), manifest.Payloads[0].Mode)

	legacyFile := filepath.Join(legacyRoot, "nested", "note.txt")
	data, err := os.ReadFile(legacyFile)
	bloodMust(t, err, "read legacy-restored payload")
	info, err := os.Stat(legacyFile)
	bloodMust(t, err, "stat legacy-restored payload")
	bloodCheck(t, string(data) == "mode-sensitive" && info.Mode().Perm() == 0o640, "legacy restore data=%q mode=%#o", data, info.Mode().Perm())
	_, err = os.Stat(filepath.Join(legacyRoot, ".env"))
	bloodCheck(t, os.IsNotExist(err), "excluded .env was restored: %v", err)
}

func TestBloodWorkspaceCheckpointReadsRC4(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	rc4 := os.Getenv("STOW_BLOOD_RC4_APP")
	if binary == "" || rc4 == "" {
		t.Skip("STOW_BLOOD_APP and STOW_BLOOD_RC4_APP are required")
	}
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "existing RC4 checkpoint"})
	root := filepath.Join(filepath.Dir(registry), "work")
	bloodMust(t, os.Chmod(filepath.Join(root, "note.txt"), 0o640), "set RC4 source mode")
	bloodMust(t, os.WriteFile(filepath.Join(root, ".env"), []byte("excluded secret"), 0o600), "write excluded env")
	home := filepath.Join(filepath.Dir(registry), "isolated-rc4-home")
	bloodMust(t, os.Mkdir(home, 0o700), "create isolated RC4 home")

	output, err := runBloodLegacyWorkspace(t, rc4, home, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry)
	bloodMust(t, err, "capture checkpoint with STOW_BLOOD_RC4_APP")
	var captured struct {
		CheckpointID string `json:"checkpoint_id"`
	}
	bloodMust(t, json.Unmarshal([]byte(output), &captured), "decode RC4 checkpoint")
	bloodCheck(t, captured.CheckpointID != "", "RC4 checkpoint output=%s", output)

	destination := filepath.Join(filepath.Dir(registry), "blood-restored")
	restored, err := runBloodWorkspaceCLI(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID,
		"--registry-dir", registry, "--root", destination)
	bloodMust(t, err, "Blood restores checkpoint captured by STOW_BLOOD_RC4_APP")
	data, err := os.ReadFile(filepath.Join(destination, "note.txt"))
	bloodMust(t, err, "read Blood-restored RC4 payload")
	info, err := os.Stat(filepath.Join(destination, "note.txt"))
	bloodMust(t, err, "stat Blood-restored RC4 payload")
	bloodCheck(t, string(data) == "existing RC4 checkpoint" && info.Mode().Perm() == 0o640,
		"Blood RC4 restore data=%q mode=%#o output=%s", data, info.Mode().Perm(), restored)
	_, err = os.Stat(filepath.Join(destination, ".env"))
	bloodCheck(t, os.IsNotExist(err), "Blood restored excluded RC4 .env: %v", err)
}
