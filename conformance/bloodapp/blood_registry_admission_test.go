package bloodapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

type registryResponse struct {
	ID     string `json:"workspace_id"`
	CP     string `json:"checkpoint_id"`
	Result struct {
		Checkpoint struct {
			ID string `json:"id"`
		} `json:"checkpoint"`
	} `json:"result"`
	Caps struct {
		Bound struct {
			Max  int `json:"max_workspaces"`
			Used int `json:"in_use"`
		} `json:"registry_bound"`
	} `json:"capabilities"`
}

func registryTask(t *testing.T, dir, seed string, options map[string]any) (string, string) {
	t.Helper()
	base := t.TempDir()
	root, path := filepath.Join(base, "root"), filepath.Join(base, "manifest")
	doc := map[string]any{"version": 1, "registry_dir": dir, "root": root, "bucket": "workspace"}
	if seed != "" {
		doc["inputs"] = []any{map[string]string{"source": seed, "destination": "data"}}
	}
	for k, v := range options {
		doc[k] = v
	}
	data, err := json.Marshal(doc)
	bloodMust(t, err, "encode")
	bloodMust(t, os.WriteFile(path, data, 0600), "manifest")
	return path, root
}

func registryAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("expected absent %s: %v", path, err)
	}
}

func TestBloodRegistryRace(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, size := range []int{128, 2 << 20} {
		for _, mode := range []string{"empty", "preseed", "serial", "uncapped"} {
			for round := range 6 {
				t.Run(fmt.Sprintf("%s/%d/%d", mode, size, round), func(t *testing.T) {
					runRegistryRace(t, mode, size)
				})
			}
		}
	}
}

type registryAttempt struct {
	root, out string
	err       error
}
type registryRace struct{ limit, prior, want int }

func runRegistryRace(t *testing.T, mode string, size int) {
	dir := t.TempDir()
	seed := filepath.Join(t.TempDir(), "seed")
	data := bytes.Repeat([]byte("x"), size)
	bloodMust(t, os.WriteFile(seed, data, 0600), "seed")
	cap, prior, want := 1, 0, 1
	if mode == "preseed" {
		cap, prior = 2, 1
		p, _ := registryTask(t, dir, "", nil)
		bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", p)
	}
	if mode == "uncapped" {
		cap, want = 0, 6
	}

	done, start := make(chan registryAttempt, 6), make(chan struct{})
	for range 6 {
		p, root := registryTask(t, dir, seed, map[string]any{"max_workspaces": cap})
		launch := func() {
			out, err := runBloodWorkspaceCLI(t, "workspace", "prepare", "--manifest", p)
			done <- registryAttempt{root, out, err}
		}
		if mode == "serial" {
			launch()
		} else {
			go func() { <-start; launch() }()
		}
	}
	close(start)

	checkRegistryRace(t, dir, data, registryRace{cap, prior, want}, done)
}

func checkRegistryRace(t *testing.T, dir string, data []byte, race registryRace, done <-chan registryAttempt) {
	seen := map[int]bool{}
	for range 6 {
		a := <-done
		if a.err != nil {
			if !strings.Contains(a.out, "registry bound reached") {
				t.Errorf("unexpected refusal %v: %s", a.err, a.out)
			}
			registryAbsent(t, a.root)
			continue
		}
		var r registryResponse
		bloodDecodeJSONLine(t, a.out, &r)
		b := r.Caps.Bound
		if b.Max != race.limit || seen[b.Used] || b.Used <= race.prior || b.Used > race.prior+race.want {
			t.Errorf("incorrect bound %+v", b)
		}
		seen[b.Used] = true
		got, err := os.ReadFile(filepath.Join(a.root, "data"))
		if err != nil || !bytes.Equal(data, got) {
			t.Errorf("seed mismatch %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, r.ID+".json")); err != nil {
			t.Error(err)
		}
	}
	rows, err := filepath.Glob(filepath.Join(dir, "*.json"))
	bloodMust(t, err, "records")
	if len(rows) != race.prior+race.want || len(seen) != race.want {
		t.Errorf("%d records, %d distinct counts", len(rows), len(seen))
	}
}

func TestBloodRegistryRepositoryRefusal(t *testing.T) {
	source, err := filepath.Abs("../..")
	bloodMust(t, err, "repository path")
	for range 3 {
		base := t.TempDir()
		file := filepath.Join(base, "seed")
		bloodMust(t, os.WriteFile(file, []byte("seed"), 0600), "seed")
		for _, kind := range []string{"valid", "mixed", "bad-ref", "missing", "capacity", "empty", "files"} {
			dir := filepath.Join(base, kind)
			repo := map[string]string{"source": source, "destination": "repo", "ref": "HEAD"}
			opts := map[string]any{"repositories": []any{repo}}
			seed := ""
			switch kind {
			case "mixed":
				seed = file
			case "bad-ref":
				repo["ref"] = "invalid"
			case "missing":
				repo["source"] = filepath.Join(base, "missing-source")
			case "capacity":
				opts["max_bytes"] = 1
			case "empty":
				opts["repositories"] = []any{}
				seed = file
			case "files":
				opts = nil
				seed = file
			}
			path, root := registryTask(t, dir, seed, opts)
			args := []string{"workspace", "prepare", "--manifest", path}
			if kind == "empty" || kind == "files" {
				bloodRunWorkspaceOK(t, args...)
				got, err := os.ReadFile(filepath.Join(root, "data"))
				bloodMust(t, err, "file control")
				bloodCheck(t, string(got) == "seed", "file input changed")
				continue
			}
			bloodRunWorkspaceFailContains(t, "repositories are unsupported", args...)
			registryAbsent(t, root)
			registryAbsent(t, dir)
		}
	}
}

func TestBloodRegistryStandingPolicy(t *testing.T) {
	for round := range 3 {
		t.Run(fmt.Sprint(round), registryPolicyMatrix)
	}
}

func registryInventory(t *testing.T, dir string) []string {
	t.Helper()
	if dir == "" {
		return nil
	}
	records, err := filepath.Glob(filepath.Join(dir, "*.json"))
	bloodMust(t, err, "inspect records")
	retained, err := filepath.Glob(filepath.Join(dir, "checkpoints", "*"))
	bloodMust(t, err, "inspect checkpoints")
	return append(records, retained...)
}

func registryPolicyMatrix(t *testing.T) {
	seed := filepath.Join(t.TempDir(), "seed")
	bloodMust(t, os.WriteFile(seed, bytes.Repeat([]byte("x"), 1024), 0600), "seed")
	registry := func(p stow.RegistryPolicy) string {
		dir := t.TempDir()
		p.Version = 1
		bloodMust(t, stow.SetRegistryPolicy(dir, p), "policy")
		return dir
	}
	request := func(dir, refusal string, args ...string) registryResponse {
		t.Helper()
		all := append([]string{"workspace"}, args...)
		if dir != "" {
			all = append(all, "--registry-dir", dir)
		}
		var r registryResponse
		if refusal != "" {
			before := registryInventory(t, dir)
			bloodRunWorkspaceFailContains(t, refusal, all...)
			after := registryInventory(t, dir)
			if fmt.Sprint(before) != fmt.Sprint(after) {
				t.Errorf("state changed %v -> %v", before, after)
			}
		} else {
			bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, all...), &r)
		}
		return r
	}
	prepare := func(dir, refusal string, opts map[string]any) (string, string) {
		path, root := registryTask(t, dir, seed, opts)
		before := registryInventory(t, dir)
		r := request("", refusal, "prepare", "--manifest", path)
		if refusal != "" {
			registryAbsent(t, root)
			bloodCheck(t, fmt.Sprint(before) == fmt.Sprint(registryInventory(t, dir)), "registry changed after refusal")
		} else if r.ID == "" {
			t.Fatal("missing id")
		}
		return r.ID, root
	}
	capture := func(dir, id, refusal, key string) string {
		args := []string{"checkpoint", "--id", id}
		if key != "" {
			args = append(args, "--request-key", key, "--timeout", "5s")
		}
		r := request(dir, refusal, args...)
		if key != "" {
			return r.Result.Checkpoint.ID
		}
		return r.CP
	}
	restore := func(dir, id, refusal string) {
		root := filepath.Join(t.TempDir(), "restore")
		request(dir, refusal, "restore", "--checkpoint-id", id, "--root", root)
		if refusal != "" {
			registryAbsent(t, root)
		}
	}
	a := registry(stow.RegistryPolicy{MaxWorkspaces: 1})
	id, _ := prepare(a, "", nil)
	restore(a, capture(a, id, "", ""), "bound")
	prepare(a, "bound", nil)
	prepare(a, "bound", map[string]any{"max_workspaces": 8})
	team := map[string]any{"team": "independent", "max_workspaces": 1}
	prepare(a, "", team)
	prepare(a, "bound", team)
	for _, v := range []any{-1, "invalid"} {
		prepare(t.TempDir(), "invalid", map[string]any{"max_workspaces": v})
	}
	c := registry(stow.RegistryPolicy{MaxCheckpoints: 1})
	first, _ := prepare(c, "", nil)
	second, _ := prepare(c, "", nil)
	one := capture(c, first, "", "receipt")
	if one == "" || capture(c, first, "", "receipt") != one {
		t.Fatal("replay mismatch")
	}
	capture(c, second, "limit", "")
	capture(c, first, "limit", "")
	capture(c, first, "capacity_exceeded", "next")
	d := registry(stow.RegistryPolicy{MaxCheckpointBytes: 1})
	id, _ = prepare(d, "", nil)
	capture(d, id, "limit", "")
	e := t.TempDir()
	id, _ = prepare(e, "", map[string]any{"max_checkpoints": 1})
	capture(e, id, "", "")
	capture(e, id, "limit", "")
	f := t.TempDir()
	id, root := prepare(f, "", nil)
	old := capture(f, id, "", "")
	bloodMust(t, os.WriteFile(filepath.Join(root, "data"), bytes.Repeat([]byte("y"), 1536), 0600), "change")
	next := capture(f, id, "", "")
	bundle, diff := filepath.Join(t.TempDir(), "archive"), filepath.Join(t.TempDir(), "delta")
	request(f, "", "export", "--checkpoint-id", old, "--output", bundle)
	request(f, "", "delta", "--from", old, "--to", next, "--output", diff)
	imp := func(dir, refusal string) { request(dir, refusal, "import", "--archive", bundle) }
	apply := func(dir, refusal string) { request(dir, refusal, "apply", "--delta", diff, "--base", old) }
	imp(registry(stow.RegistryPolicy{MaxCheckpointBytes: 1}), "limit")
	h := registry(stow.RegistryPolicy{MaxCheckpoints: 1})
	imp(h, "")
	imp(h, "")
	apply(h, "limit")
	z := t.TempDir()
	imp(z, "")
	apply(z, "")
	restore(z, old, "")
	lock, err := workspace.AcquireMutation(z)
	bloodMust(t, err, "mutation")
	defer lock.Release()
	restore(z, old, "busy")
}

func TestBloodRegistryInvalidState(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "abc"})
	cp := bloodCheckpointID(t, dir, id)
	bloodMust(t, stow.SetRegistryPolicy(dir, stow.RegistryPolicy{Version: 1, MaxCheckpoints: 2}), "policy")
	bloodMust(t, os.WriteFile(filepath.Join(dir, "checkpoints", cp, "manifest.json"), []byte("{"), 0600), "damage checkpoint")
	bloodRunWorkspaceFailContains(t, "invalid retained", "workspace", "checkpoint", "--id", id, "--registry-dir", dir)
	for _, bad := range []string{"{", `{"version":2}`, `{"version":1,"max_checkpoints":-1}`} {
		bloodMust(t, os.WriteFile(filepath.Join(dir, ".stow", "policy.json"), []byte(bad), 0600), "damage policy")
		path, root := registryTask(t, dir, "", nil)
		bloodRunWorkspaceFailContains(t, "invalid", "workspace", "prepare", "--manifest", path)
		registryAbsent(t, root)
	}
}

func TestBloodRegistryMalformedRegistration(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"note": "contents"})
	bloodMust(t, stow.SetRegistryPolicy(dir, stow.RegistryPolicy{Version: 1, MaxWorkspaces: 2}), "set policy")
	rewriteBloodWorkspaceRecord(t, dir, id, func(r map[string]any) { r["owned"] = "yes" })
	bloodRunWorkspaceFail(t, "workspace", "handoff", "--id", id, "--registry-dir", dir)
	path, root := registryTask(t, dir, "", nil)
	bloodRunWorkspaceFailContains(t, "invalid registry entry", "workspace", "prepare", "--manifest", path)
	registryAbsent(t, root)
}

func TestBloodRegistryMCPAdmission(t *testing.T) {
	f := startBloodWorkspaceMCPFixture(t)
	defer f.process.close(t)
	first := bloodMCPCreateCheckpoint(t, f.process, f.wid, "before-policy")
	bloodMust(t, stow.SetRegistryPolicy(f.registry, stow.RegistryPolicy{Version: 1, MaxCheckpoints: 1}), "set live policy")
	bloodMCPResolveCheckpoint(t, f.process, f.wid, "before-policy", first)
	r := bloodMCPRawCall(t, f.process, "stow_checkpoint_create", map[string]any{"workspace_id": f.wid, "request_key": "after-policy"})
	bloodCheck(t, r.IsError && strings.Contains(toolResultText(r), "capacity_exceeded"), "MCP admission: %s", toolResultText(r))
	entries, err := os.ReadDir(filepath.Join(f.registry, "checkpoints"))
	bloodMust(t, err, "inspect retained")
	bloodCheck(t, len(entries) == 1 && entries[0].Name() == first, "retained checkpoints: %v", entries)
}

func TestBloodRegistryHandoffCollision(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"note": "contents"})
	cp := bloodCheckpointID(t, dir, id)
	base := t.TempDir()
	archive := filepath.Join(base, "bundle")
	for _, output := range []string{archive, base + "/./bundle", filepath.Join(archive, "ref")} {
		bloodRunWorkspaceFailContains(t, "distinct", "workspace", "handoff", "--id", id, "--checkpoint-id", cp,
			"--registry-dir", dir, "--archive", archive, "--output", output)
		registryAbsent(t, archive)
	}
	bloodRunWorkspaceFailContains(t, "directory", "workspace", "handoff", "--id", id, "--checkpoint-id", cp,
		"--registry-dir", dir, "--archive", archive, "--output", t.TempDir())
	registryAbsent(t, archive)
}

func TestBloodRegistryHandoffLateReferenceFailure(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"note": "contents"})
	cp := bloodCheckpointID(t, dir, id)
	base := t.TempDir()
	archive := filepath.Join(base, "bundle")
	blocked := filepath.Join(base, "blocked")
	bloodMust(t, os.Symlink(filepath.Join(base, "missing"), blocked), "block reference parent")
	ref := filepath.Join(blocked, "ref.json")
	args := []string{"workspace", "handoff", "--id", id, "--checkpoint-id", cp, "--registry-dir", dir, "--archive", archive, "--output", ref}
	bloodRunWorkspaceFailContains(t, "archive published; handoff reference unconfirmed", args...)
	registryAbsent(t, ref)
	before, err := os.ReadFile(archive)
	bloodMust(t, err, "read retained archive")
	bloodRunWorkspaceOK(t, "workspace", "preview", "--archive", archive)
	bloodRunWorkspaceFailContains(t, "already exists", args...)
	after, err := os.ReadFile(archive)
	bloodMust(t, err, "read archive after retry")
	bloodCheck(t, bytes.Equal(before, after), "retry changed published archive")
}

func TestBloodRegistryHandoff(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"note": "contents"})
	cp := bloodCheckpointID(t, dir, id)
	base := t.TempDir()
	ref, archive := filepath.Join(base, "ref.json"), filepath.Join(base, "bundle")
	bloodRunWorkspaceOK(t, "workspace", "handoff", "--id", id, "--checkpoint-id", cp, "--registry-dir", dir, "--archive", archive, "--output", ref)
	raw, err := os.ReadFile(ref)
	bloodMust(t, err, "handoff")
	var doc map[string]any
	bloodMust(t, json.Unmarshal(raw, &doc), "decode handoff")
	data, err := os.ReadFile(archive)
	bloodMust(t, err, "archive")
	evidence := doc["archive"].(map[string]any)
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	bloodCheck(t, evidence["sha256"] == digest && evidence["files"] == float64(1) && evidence["bytes"] == float64(len(data)), "wrong evidence: %v", evidence)
	dest := t.TempDir()
	root := filepath.Join(base, "restored")
	args := []string{"workspace", "adopt", "--handoff", ref, "--registry-dir", dest, "--root", root, "--expect-sha256", digest}
	doc["workspace_id"] = "ws_other"
	wrong, err := json.Marshal(doc)
	bloodMust(t, err, "encode mismatch")
	bloodMust(t, os.WriteFile(ref, wrong, 0600), "replace reference")
	bloodRunWorkspaceFailContains(t, "identity", args...)
	registryAbsent(t, filepath.Join(dest, "checkpoints"))
	registryAbsent(t, root)
	bloodMust(t, os.WriteFile(ref, raw, 0600), "restore reference")
	bloodRunWorkspaceFail(t, "workspace", "adopt", "--handoff", ref, "--registry-dir", dest,
		"--root", filepath.Join(base, "missing", "restored"), "--expect-sha256", digest)
	registryAbsent(t, filepath.Join(dest, "checkpoints", cp))
	registryAbsent(t, filepath.Join(base, "missing"))
	bloodMust(t, stow.SetRegistryPolicy(dest, stow.RegistryPolicy{Version: 1, MaxCheckpointBytes: 1}), "set byte limit")
	bloodRunWorkspaceFailContains(t, "limit", args...)
	registryAbsent(t, filepath.Join(dest, "checkpoints", cp))
	registryAbsent(t, root)
	bloodMust(t, stow.SetRegistryPolicy(dest, stow.RegistryPolicy{Version: 1, MaxCheckpointBytes: 8, MaxWorkspaces: 1}), "allow exact bytes")
	var r registryResponse
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, args...), &r)
	bloodCheck(t, r.Caps.Bound.Max == 1 && r.Caps.Bound.Used == 1, "restore bound: %+v", r)
	got, err := os.ReadFile(filepath.Join(root, "note"))
	bloodMust(t, err, "restored file")
	bloodCheck(t, string(got) == "contents", "incorrect bytes")
}

func TestBloodRegistryTeamBounds(t *testing.T) {
	dir := t.TempDir()
	for _, team := range []string{"red", "blue"} {
		registry := filepath.Join(dir, "teams", team)
		bloodMust(t, stow.SetRegistryPolicy(registry, stow.RegistryPolicy{Version: 1, MaxWorkspaces: 1}), "set team limit")
		for i := range 2 {
			path, root := registryTask(t, dir, "", map[string]any{"team": team, "max_workspaces": 8})
			args := []string{"workspace", "prepare", "--manifest", path}
			if i == 1 {
				bloodRunWorkspaceFailContains(t, "bound", args...)
				registryAbsent(t, root)
				continue
			}
			var r registryResponse
			bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, args...), &r)
			bloodCheck(t, r.Caps.Bound.Max == 1 && r.Caps.Bound.Used == 1, "team bound: %+v", r)
			bloodRunWorkspaceOK(t, "workspace", "resume", "--id", r.ID, "--team", team, "--registry-dir", dir)
		}
	}
}

func TestBloodRegistryImportLocks(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "hello"})
	cp := bloodCheckpointID(t, dir, id)
	archive := filepath.Join(t.TempDir(), "archive")
	bloodRunWorkspaceOK(t, "workspace", "export", "--registry-dir", dir, "--checkpoint-id", cp, "--output", archive)
	dest := t.TempDir()
	args := []string{"workspace", "import", "--registry-dir", dest, "--archive", archive}
	t.Run("mutation", func(t *testing.T) {
		lock, err := workspace.AcquireMutation(dest)
		bloodMust(t, err, "mutation")
		defer lock.Release()
		bloodRunWorkspaceFailContains(t, "busy", args...)
	})
	t.Run("capture", func(t *testing.T) {
		lock, err := workspace.AcquireCapture(dest, id)
		bloodMust(t, err, "capture")
		defer lock.Release()
		bloodRunWorkspaceFailContains(t, "in progress", args...)
	})
	registryAbsent(t, filepath.Join(dest, "checkpoints"))
	bloodRunWorkspaceOK(t, args...)
	lock, err := workspace.AcquireMutation(dest)
	bloodMust(t, err, "lock imported checkpoint")
	defer lock.Release()
	bloodRunWorkspaceFailContains(t, "busy", args...)
}
