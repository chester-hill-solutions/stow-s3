package bloodapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

type cleanupRow struct {
	ID, Dir, Reason   string
	Readable, Removed bool
}

func cleanupResult(t *testing.T, registry, id, verb string, flags ...string) cleanupRow {
	t.Helper()
	args := append([]string{"workspace", verb, "--registry-dir", registry}, flags...)
	var reply struct{ Results []cleanupRow }
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, args...), &reply)
	bloodCheck(t, len(reply.Results) == 1 && reply.Results[0].ID == id, "%s: %+v", verb, reply)
	return reply.Results[0]
}

func expiredRegistry(t *testing.T) (registry, id, root, record string) {
	t.Helper()
	registry, id = prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "original"})
	record = rewriteBloodWorkspaceRecord(t, registry, id, func(r map[string]any) {
		root = r["dir"].(string)
		r["last_used"] = "2001-01-01T00:00:00Z"
		r["ttl_seconds"] = 1
	})
	return
}

func TestBloodRegistryCleanupHeld(t *testing.T) {
	for _, verb := range []string{"collect", "prune"} {
		t.Run(verb, func(t *testing.T) {
			registry, id, root, record := expiredRegistry(t)
			hold, err := stow.AddRecoveryHold(t.Context(), registry, stow.RecoveryHoldRequest{ID: "hold-expired", Owner: "host", References: []stow.RecoveryReference{{WorkspaceID: id}}})
			bloodMust(t, err, "hold")
			moved := verb == "prune"
			if moved {
				bloodMust(t, os.Rename(root, root+".moved"), "move")
			}
			base := filepath.Dir(registry)
			before := migrationSnapshot(t, base)
			listed := cleanupResult(t, registry, id, "list")
			bloodCheck(t, listed.Readable == !moved && listed.Dir == root && maps.Equal(before, migrationSnapshot(t, base)), "list modified state or misreported entry: %+v", listed)
			held := cleanupResult(t, registry, id, verb)
			bloodCheck(t, !held.Removed && strings.Contains(held.Reason, "retained recovery dependency"), "held: %+v", held)
			_, err = os.Stat(record)
			bloodMust(t, err, "held record")
			_, err = stow.ReleaseRecoveryHold(t.Context(), registry, hold.ID, hold.Owner)
			bloodMust(t, err, "release")
			row := cleanupResult(t, registry, id, verb)
			bloodCheck(t, row.Removed, "released: %+v", row)
			_, err = os.Stat(record)
			bloodCheck(t, errors.Is(err, os.ErrNotExist), "record retained: %v", err)
			if moved {
				_, err = os.Stat(root + ".moved/note.txt")
				bloodMust(t, err, "moved data")
			} else {
				_, err = os.Stat(root)
				bloodCheck(t, errors.Is(err, os.ErrNotExist), "root retained: %v", err)
			}
		})
	}
}

func TestBloodRegistryCleanupIdentity(t *testing.T) {
	for _, kind := range []string{"replacement", "file", "unowned", "wrong-id", "conflicting-root", "unreadable", "bad-date"} {
		t.Run(kind, func(t *testing.T) {
			registry, id, root, record := expiredRegistry(t)
			switch kind {
			case "replacement", "file":
				bloodMust(t, os.Rename(root, root+".moved"), "move")
				if kind == "file" {
					bloodMust(t, os.WriteFile(root, []byte("replacement"), 0600), "replace")
				} else {
					bloodMust(t, os.Mkdir(root, 0700), "replace")
					bloodMust(t, os.WriteFile(filepath.Join(root, "keep"), []byte("replacement"), 0600), "seed")
				}
			case "unowned":
				rewriteBloodWorkspaceRecord(t, filepath.Join(root, ".stow"), "manifest", func(m map[string]any) { m["owned"] = false })
			case "wrong-id":
				rewriteBloodWorkspaceRecord(t, registry, id, func(m map[string]any) { m["id"] = "other" })
			case "conflicting-root":
				rewriteBloodWorkspaceRecord(t, registry, id, func(m map[string]any) { m["root"] = root + ".other" })
			case "unreadable":
				bloodMust(t, os.WriteFile(record, []byte("{"), 0600), "corrupt")
			case "bad-date":
				rewriteBloodWorkspaceRecord(t, registry, id, func(m map[string]any) { m["last_used"] = "invalid" })
			}
			before := migrationSnapshot(t, filepath.Dir(registry))
			listed := cleanupResult(t, registry, id, "list")
			if listed.Readable || !maps.Equal(before, migrationSnapshot(t, filepath.Dir(registry))) {
				t.Errorf("list: %+v", listed)
			}
			for _, verb := range []string{"prune", "collect"} {
				row := cleanupResult(t, registry, id, verb)
				bloodCheck(t, !row.Removed && row.Reason != "expired", "%s: %+v", verb, row)
			}
			bloodRunWorkspaceFail(t, "workspace", "destroy", "--registry-dir", registry, "--id", id)
			_, err := os.Stat(record)
			bloodMust(t, err, "registration")
			_, err = os.Stat(root)
			bloodMust(t, err, "protected root")
		})
	}
}

func TestBloodRegistryCleanupAdopted(t *testing.T) {
	registry := t.TempDir()
	root := filepath.Join(t.TempDir(), "existing")
	bloodMust(t, os.Mkdir(root, 0700), "create adopted directory")
	ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root, RegistryDir: registry})
	bloodMust(t, err, "adopt directory with Go")
	bloodMust(t, ws.Close(), "close adopted workspace")
	id := ws.ID()
	listed := cleanupResult(t, registry, id, "list")
	bloodCheck(t, listed.Readable, "Go registration unreadable: %+v", listed)
	row := cleanupResult(t, registry, id, "collect")
	bloodCheck(t, !row.Removed && row.Reason == "adopted", "collect: %+v", row)
	bloodRunWorkspaceFailContains(t, "adopted", "workspace", "destroy", "--id", id, "--registry-dir", registry)
	bloodMust(t, os.Rename(root, root+".moved"), "move adopted directory")
	row = cleanupResult(t, registry, id, "prune")
	bloodCheck(t, !row.Removed && row.Reason == "gone-adopted", "prune: %+v", row)
	row = cleanupResult(t, registry, id, "prune", "--include-adopted")
	bloodCheck(t, row.Removed && row.Reason == "pruned-adopted", "opt-in: %+v", row)
	_, err = os.Stat(root + ".moved")
	bloodMust(t, err, "adopted directory retained")
}

func TestBloodRegistryCleanupDestroy(t *testing.T) {
	for _, kind := range []string{"foreign", "home", "missing", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			registry, id, root, record := expiredRegistry(t)
			kept := root
			switch kind {
			case "foreign":
				_, _, other, _ := expiredRegistry(t)
				rewriteBloodWorkspaceRecord(t, registry, id, func(m map[string]any) { m["dir"] = other })
				kept = other
			case "home":
				t.Setenv("HOME", filepath.Join(root, ".stow"))
			case "missing", "symlink":
				kept = root + ".moved"
				bloodMust(t, os.Rename(root, kept), "move root")
				if kind == "symlink" {
					bloodMust(t, os.Symlink(kept, root), "link moved root")
				}
			}
			bloodRunWorkspaceFail(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
			_, err := os.Stat(record)
			bloodMust(t, err, "registration retained")
			content, err := os.ReadFile(filepath.Join(kept, "note.txt"))
			bloodMust(t, err, "protected content")
			bloodCheck(t, string(content) == "original", "changed protected content")
		})
	}
}

// A held checkpoint must prevent partial deletion of its siblings, regardless
// of the order returned by the filesystem.
func TestBloodRegistryCleanupCheckpointSet(t *testing.T) {
	registry, id, root, _ := expiredRegistry(t)
	first := bloodCheckpointID(t, registry, id)
	bloodMust(t, os.WriteFile(filepath.Join(root, "note.txt"), []byte("second"), 0600), "change input")
	second := bloodCheckpointID(t, registry, id)
	bloodCheck(t, first != second, "expected distinct checkpoints")
	dir := filepath.Join(registry, "checkpoints")
	before := migrationSnapshot(t, dir)
	for _, cp := range []string{first, second} {
		lease, err := workspace.AcquireCheckpointReadAttachment(registry, cp)
		bloodMust(t, err, "hold checkpoint")
		out, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
		bloodMust(t, lease.Release(), "release checkpoint")
		bloodCheck(t, err != nil && strings.Contains(out, "checkpoint is in use"), "refusal: %v %s", err, out)
		bloodCheck(t, maps.Equal(before, migrationSnapshot(t, dir)), "destroy changed checkpoint set with %s held", cp)
	}
	bloodRunWorkspaceOK(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
	for _, path := range []string{root, filepath.Join(dir, first), filepath.Join(dir, second)} {
		_, err := os.Stat(path)
		bloodCheck(t, errors.Is(err, os.ErrNotExist), "destroy retained %s: %v", path, err)
	}
}

func TestBloodRegistryCleanupIncomplete(t *testing.T) {
	registry, id, root, record := expiredRegistry(t)
	cp := bloodCheckpointID(t, registry, id)
	base := filepath.Join(registry, "checkpoints")
	dir := filepath.Join(base, cp)
	// An unlisted leaf forces a real late failure, including when run as root.
	bloodMust(t, os.WriteFile(filepath.Join(dir, "keep"), []byte("foreign"), 0600), "inject unknown data")
	row := cleanupResult(t, registry, id, "collect")
	registryAbsent(t, root)
	registryAbsent(t, dir)
	bloodCheck(t, !row.Removed && strings.Contains(row.Reason, "cleanup incomplete"), "late cleanup: %+v", row)
	entries, err := os.ReadDir(base)
	bloodMust(t, err, "retirement inventory")
	bloodCheck(t, len(entries) == 1 && strings.HasPrefix(entries[0].Name(), ".checkpoint-retired."), "unexpected inventory: %v", entries)
	retired := filepath.Join(base, entries[0].Name())
	for _, path := range []string{record, filepath.Join(retired, "manifest.json")} {
		_, err := os.Stat(path)
		bloodMust(t, err, "retain cleanup evidence")
	}
	registryAbsent(t, filepath.Join(retired, "files", "note.txt"))
	child := filepath.Join(registry, "ordinary")
	task, _ := registryTask(t, registry, "", map[string]any{"root": child})
	var sibling registryResponse
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", task), &sibling)
	bloodRunWorkspaceOK(t, "workspace", "destroy", "--registry-dir", registry, "--id", sibling.ID)
	registryAbsent(t, child)
	keep := filepath.Join(retired, "keep")
	data, err := os.ReadFile(keep)
	bloodMust(t, err, "foreign content")
	bloodCheck(t, string(data) == "foreign", "foreign content changed")
	bloodMust(t, os.Remove(keep), "resolve obstruction")
	lease, err := workspace.AcquireCheckpointReadAttachment(registry, cp)
	bloodMust(t, err, "hold retired checkpoint")
	row = cleanupResult(t, registry, id, "prune")
	bloodMust(t, lease.Release(), "release checkpoint")
	bloodCheck(t, !row.Removed && strings.Contains(row.Reason, "checkpoint is in use"), "leased retry: %+v", row)
	row = cleanupResult(t, registry, id, "prune")
	bloodCheck(t, row.Removed, "retry: %+v", row)
	registryAbsent(t, retired)
	registryAbsent(t, record)
}

func TestBloodRegistryCleanupUnknownCheckpoint(t *testing.T) {
	registry, id, root, record := expiredRegistry(t)
	cp := bloodCheckpointID(t, registry, id)
	dir := filepath.Join(registry, "checkpoints", cp)
	bloodMust(t, os.Remove(filepath.Join(dir, "manifest.json")), "remove ownership")
	bloodMust(t, os.Rename(root, root+".moved"), "move root")
	row := cleanupResult(t, registry, id, "prune")
	bloodCheck(t, !row.Removed && strings.Contains(row.Reason, "checkpoint not found"), "unknown owner: %+v", row)
	_, err := os.Stat(record)
	bloodMust(t, err, "retain registration")
	_, err = os.Stat(filepath.Join(dir, "files", "note.txt"))
	bloodMust(t, err, "retain unknown payload")
}

func TestBloodRegistryCleanupOverlap(t *testing.T) {
	for _, kind := range []string{"nested", "alias", "registry"} {
		t.Run(kind, func(t *testing.T) {
			registry, id, root, record := expiredRegistry(t)
			if kind == "registry" {
				nested := filepath.Join(root, "registry")
				bloodMust(t, os.Rename(registry, nested), "move registry")
				bloodMust(t, os.Symlink(nested, registry), "alias registry")
				bloodRunWorkspaceFail(t, "workspace", "collect", "--registry-dir", registry)
				registry = nested
				record = filepath.Join(nested, filepath.Base(record))
			} else {
				parent := root
				if kind == "alias" {
					parent = filepath.Join(t.TempDir(), "alias")
					bloodMust(t, os.Symlink(root, parent), "alias parent")
				}
				child, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: filepath.Join(parent, "child"), RegistryDir: registry})
				bloodMust(t, err, "register child")
				bloodMust(t, child.Close(), "close child")
				if kind == "alias" {
					rewriteBloodWorkspaceRecord(t, registry, child.ID(), func(r map[string]any) { r["dir"] = filepath.Join(parent, "child") })
				}
				_, err = stow.AddRecoveryHold(t.Context(), registry, stow.RecoveryHoldRequest{ID: "hold-child", Owner: "host", References: []stow.RecoveryReference{{WorkspaceID: child.ID()}}})
				bloodMust(t, err, "hold child")
				sibling, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root + "-sibling", RegistryDir: registry})
				bloodMust(t, err, "register sibling")
				bloodMust(t, sibling.Close(), "close sibling")
				bloodRunWorkspaceOK(t, "workspace", "destroy", "--id", sibling.ID(), "--registry-dir", registry)
				_, err = os.Stat(sibling.Dir())
				bloodCheck(t, errors.Is(err, os.ErrNotExist), "unrelated sibling retained: %v", err)
			}
			bloodRunWorkspaceFail(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
			bloodRunWorkspaceOK(t, "workspace", "collect", "--registry-dir", registry)
			_, err := os.Stat(record)
			bloodMust(t, err, "retain parent record")
			if kind != "registry" {
				_, err = os.Stat(filepath.Join(root, "child", ".stow", "manifest.json"))
				bloodMust(t, err, "retain child manifest")
			}
		})
	}
}

func TestBloodRegistryCleanupJournal(t *testing.T) {
	for _, kind := range []string{"bad-expiry", "checksum", "expired"} {
		t.Run(kind, func(t *testing.T) {
			registry, id, _, record := expiredRegistry(t)
			req := stow.RecoveryHoldRequest{ID: "journal", Owner: "host", References: []stow.RecoveryReference{{WorkspaceID: id}}, ExpiresAt: time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)}
			if kind == "bad-expiry" {
				req.ExpiresAt = time.Time{}
			}
			_, err := stow.AddRecoveryHold(t.Context(), registry, req)
			bloodMust(t, err, "write Go journal")
			if kind == "expired" {
				bloodRunWorkspaceOK(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
				return
			}
			path := filepath.Join(registry, ".stow", "recovery-holds.json")
			raw, err := os.ReadFile(path)
			bloodMust(t, err, "read journal")
			var doc struct {
				Identity string          `json:"identity"`
				Version  int             `json:"version"`
				Holds    json.RawMessage `json:"holds"`
				Checksum string          `json:"checksum"`
			}
			bloodMust(t, json.Unmarshal(raw, &doc), "decode journal")
			if kind == "bad-expiry" {
				doc.Holds = bytes.Replace(doc.Holds, []byte(`"expires_at":"0001-01-01T00:00:00Z"`), []byte(`"expires_at":"not-a-time"`), 1)
				bloodCheck(t, bytes.Contains(doc.Holds, []byte("not-a-time")), "expected Go zero expiry")
				doc.Checksum = fmt.Sprintf("%x", sha256.Sum256(doc.Holds))
			} else {
				doc.Checksum = strings.Repeat("0", 64)
			}
			damaged, err := json.Marshal(doc)
			bloodMust(t, err, "encode journal")
			bloodMust(t, os.WriteFile(path, damaged, 0600), "damage journal")
			bloodRunWorkspaceFailContains(t, "recovery hold state unreadable", "workspace", "destroy", "--id", id, "--registry-dir", registry)
			row := cleanupResult(t, registry, id, "collect")
			bloodCheck(t, !row.Removed && strings.Contains(row.Reason, "recovery hold state unreadable"), "collect: %+v", row)
			_, err = os.Stat(record)
			bloodMust(t, err, "preserve registration")
		})
	}
}

func TestBloodRegistryCleanupRelative(t *testing.T) {
	registry, id, root, record := expiredRegistry(t)
	rewriteBloodWorkspaceRecord(t, registry, id, func(r map[string]any) { r["dir"] = filepath.Base(root) })
	t.Chdir(filepath.Dir(root))
	bloodRunWorkspaceFail(t, "workspace", "destroy", "--id", id, "--registry-dir", registry)
	row := cleanupResult(t, registry, id, "collect")
	bloodCheck(t, !row.Removed, "relative collect: %+v", row)
	t.Chdir(t.TempDir())
	row = cleanupResult(t, registry, id, "prune")
	bloodCheck(t, !row.Removed, "relative prune: %+v", row)
	_, err := os.Stat(record)
	bloodMust(t, err, "retain ambiguous entry")
}

func TestBloodRegistryCleanupListError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry")
	bloodMust(t, os.WriteFile(path, []byte("not a directory"), 0600), "obstruct registry")
	bloodRunWorkspaceFail(t, "workspace", "list", "--registry-dir", path)
}

func registryOverlapHandoff(t *testing.T) string {
	t.Helper()
	source, wid := prepareBloodWorkspaceFiles(t, map[string]string{"data": "payload"})
	foreign := bloodCheckpointID(t, source, wid)
	base := t.TempDir()
	ref := filepath.Join(base, "ref")
	bloodRunWorkspaceOK(t, "workspace", "handoff", "--id", wid, "--registry-dir", source, "--checkpoint-id", foreign, "--archive", filepath.Join(base, "bundle"), "--output", ref)
	return ref
}

func TestBloodRegistryAdmissionOverlap(t *testing.T) {
	dir := t.TempDir()
	prepare := func(root string) string {
		t.Helper()
		p, _ := registryTask(t, dir, "", map[string]any{"root": root})
		var r registryResponse
		bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", p), &r)
		return r.ID
	}
	parent := filepath.Join(dir, "work")
	id := prepare(parent)
	sibling := prepare(parent + "-sibling.json")
	alias := filepath.Join(t.TempDir(), "alias")
	bloodMust(t, os.Symlink(dir, alias), "alias ancestor")
	keep := filepath.Join(parent, "note")
	bloodMust(t, os.WriteFile(keep, []byte("original"), 0600), "seed parent")
	cp := bloodCheckpointID(t, dir, id)
	ref := registryOverlapHandoff(t)
	before := registryInventory(t, dir)
	contents := migrationSnapshot(t, parent)
	for _, verb := range []string{"prepare", "alias", "restore", "adopt"} {
		t.Run(verb, func(t *testing.T) {
			root := filepath.Join(alias, "work", verb)
			var args []string
			switch verb {
			case "prepare", "alias":
				if verb == "prepare" {
					root = filepath.Join(parent, verb)
				}
				p, _ := registryTask(t, dir, keep, map[string]any{"root": root})
				args = []string{"workspace", "prepare", "--manifest", p}
			case "restore":
				args = []string{"workspace", verb, "--checkpoint-id", cp, "--registry-dir", dir, "--root", root}
			case "adopt":
				args = []string{"workspace", verb, "--handoff", ref, "--registry-dir", dir, "--root", root}
			}
			bloodRunWorkspaceFailContains(t, "overlapping", args...)
			registryAbsent(t, root)
			bloodCheck(t, slices.Equal(before, registryInventory(t, dir)), "registration or checkpoint published")
			bloodCheck(t, maps.Equal(contents, migrationSnapshot(t, parent)), "parent changed")
		})
	}
	for _, workspace := range []string{id, sibling} {
		bloodRunWorkspaceOK(t, "workspace", "destroy", "--registry-dir", dir, "--id", workspace)
	}
}
