package bloodapp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releasedWorkspaceFiles(t *testing.T, root string) {
	t.Helper()
	for path, want := range map[string]string{"seed.txt": "seed", "report.md": "candidate\n"} {
		got, err := os.ReadFile(filepath.Join(root, path))
		bloodMust(t, err, "read "+path)
		bloodCheck(t, string(got) == want, "%s changed: %q", path, got)
	}
	info, err := os.Stat(filepath.Join(root, "report.md"))
	bloodMust(t, err, "stat restored report")
	bloodCheck(t, info.Mode().Perm() == 0o640, "restored mode=%#o", info.Mode().Perm())
	_, err = os.Stat(filepath.Join(root, ".env"))
	bloodCheck(t, os.IsNotExist(err), "sensitive canary restored: %v", err)
}

// Published RC4 wrote checkpoint-private payloads with the process umask.
// Old checkpoints stay untouched: restore them with Blood or transfer an
// digest-verified handoff to another registry, including a 0.4.4 registry.
func TestBloodReleasedWorkspaceRecovery(t *testing.T) {
	b := releaseBinaries(t)
	fixture := prepareBloodWorkspaceServe(t, b.previous)
	base := filepath.Dir(fixture.root)
	home := t.TempDir()
	run := func(binary string, args ...string) string {
		t.Helper()
		output, err := runBloodLegacyWorkspace(t, binary, home, append([]string{"workspace"}, args...)...)
		bloodCheck(t, err == nil, "workspace %v: %v: %s", args, err, output)
		return output
	}
	var old, rc4 struct {
		ID string `json:"checkpoint_id"`
	}
	checkpoint := []string{"checkpoint", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--portable"}
	bloodMust(t, json.Unmarshal([]byte(run(b.previous, checkpoint...)), &old), "capture 0.4.4 checkpoint")
	report := filepath.Join(fixture.root, "report.md")
	bloodMust(t, os.WriteFile(report, []byte("candidate\n"), 0o640), "write report")
	bloodMust(t, os.Chmod(report, 0o640), "set source permissions")
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, ".env"), []byte("excluded"), 0o600), "write canary")
	bloodMust(t, json.Unmarshal([]byte(run(b.rc4, append(checkpoint, "--parent", old.ID)...)), &rc4), "capture RC4 checkpoint")
	bloodCheck(t, old.ID != "" && rc4.ID != "" && old.ID != rc4.ID, "missing checkpoint identities")
	chk := filepath.Join(fixture.registry, "checkpoints", rc4.ID)
	before := migrationSnapshot(t, chk)
	restore := []string{"restore", "--registry-dir", fixture.registry, "--checkpoint-id", rc4.ID, "--root"}
	refused := filepath.Join(base, "in-place-rollback")
	output, err := runBloodLegacyWorkspace(t, b.previous, home, append([]string{"workspace"}, append(restore, refused)...)...)
	bloodCheck(t, err != nil && strings.Contains(output, "invalid mode"), "unexpected legacy direct restore: %v: %s", err, output)
	_, err = os.Stat(refused)
	bloodCheck(t, os.IsNotExist(err), "failed restore published a workspace")
	recovered := filepath.Join(base, "recovered")
	run(b.candidate, append(restore, recovered)...)
	releasedWorkspaceFiles(t, recovered)
	for i, writer := range []string{b.rc4, b.candidate} {
		base := t.TempDir()
		archive := filepath.Join(base, "portable.tar.gz")
		ref := filepath.Join(base, "handoff.json")
		run(writer, "handoff", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--checkpoint-id", rc4.ID, "--archive", archive, "--output", ref)
		data, err := os.ReadFile(archive)
		bloodMust(t, err, "read handoff archive")
		dest := filepath.Join(base, "adopted")
		args := []string{"adopt", "--registry-dir", filepath.Join(base, "separate"), "--root", dest, "--handoff", ref, "--expect-sha256"}
		_, err = runBloodLegacyWorkspace(t, b.previous, home, append([]string{"workspace"}, append(args, strings.Repeat("0", 64))...)...)
		bloodCheck(t, err != nil, "0.4.4 adopted handoff %d with the wrong digest", i)
		run(b.previous, append(args, fmt.Sprintf("%x", sha256.Sum256(data)))...)
		releasedWorkspaceFiles(t, dest)
	}
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, chk)), "recovery rewrote the RC4 checkpoint")
}
