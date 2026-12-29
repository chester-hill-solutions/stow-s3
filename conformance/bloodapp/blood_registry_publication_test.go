package bloodapp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

func TestBloodRegistryPrepareRechecksRoot(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, mode := range []string{"replacement", "marker", "intact"} {
		t.Run(mode, func(t *testing.T) { registrySwap(t, binary, mode) })
	}
}

func registrySwap(t *testing.T, binary, mode string) {
	dir := t.TempDir()
	p, root := registryTask(t, dir, "", nil)
	lock, err := workspace.AcquireMutation(dir)
	bloodMust(t, err, "hold publication")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "workspace", "prepare", "--manifest", p)
	bloodMust(t, cmd.Start(), "start prepare")
	func() {
		defer lock.Release()
		marker := filepath.Join(root, ".stow", "manifest.json")
		for {
			if _, err := os.Stat(filepath.Join(root, ".stow", "index.json")); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("no provisional root")
			case <-time.After(time.Millisecond):
			}
		}
		if mode == "replacement" {
			bloodMust(t, os.Rename(root, root+"-original"), "move provisional root")
			bloodMust(t, os.Mkdir(root, 0700), "replace")
			bloodMust(t, os.Rename(filepath.Join(root+"-original", ".stow"), filepath.Join(root, ".stow")), "copy marker")
		}
		if mode == "marker" {
			bloodMust(t, os.WriteFile(marker, []byte("{}"), 0600), "replace marker")
		}
	}()
	err = cmd.Wait()
	if mode == "intact" {
		bloodMust(t, err, "unchanged root")
		return
	}
	if err == nil || len(registryInventory(t, dir)) != 0 {
		t.Fatal("registered changed root")
	}
	if mode == "replacement" {
		_, err = os.Stat(root)
		bloodMust(t, err, "preserve replacement")
	}
}

func changeRegistration(t *testing.T, dir, id string) {
	path := filepath.Join(dir, id+".json")
	data, err := os.ReadFile(path)
	bloodMust(t, err, "registration")
	var r map[string]any
	bloodMust(t, json.Unmarshal(data, &r), "decode")
	r["id"] = "ws_other"
	data, err = json.Marshal(r)
	bloodMust(t, err, "encode")
	bloodMust(t, os.WriteFile(path, data, 0600), "change registration")
}

func TestBloodRegistryReplayScope(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "abc"})
	args := []string{"workspace", "checkpoint", "--id", id, "--registry-dir", dir, "--request-key", "key", "--timeout", "5s"}
	bloodRunWorkspaceOK(t, args...)
	changeRegistration(t, dir, id)
	for _, a := range [][]string{args, append(args, "--resolve")} {
		out, err := runBloodWorkspaceCLI(t, a...)
		if err == nil || strings.Contains(out, "cp_") {
			t.Errorf("returned foreign receipt: %s", out)
		}
	}
}

func TestBloodRegistryCaptureIdentity(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "abc"})
	args := []string{"workspace", "checkpoint", "--id", id, "--registry-dir", dir, "--request-key", "original", "--timeout", "5s"}
	bloodRunWorkspaceOK(t, args...)
	rewriteBloodWorkspaceRecord(t, dir, id, func(r map[string]any) { r["root"] = t.TempDir() })
	bloodRunWorkspaceFail(t, args...)
	bloodRunWorkspaceFail(t, append(args, "--resolve")...)
	bloodRunWorkspaceFail(t, "workspace", "checkpoint", "--id", id, "--registry-dir", dir)
}

func TestBloodRegistryMCPReplayScope(t *testing.T) {
	f := startBloodWorkspaceMCPFixture(t)
	defer f.process.close(t)
	cp := bloodMCPCreateCheckpoint(t, f.process, f.wid, "key")
	changeRegistration(t, f.registry, f.wid)
	for _, tool := range []string{"stow_checkpoint_create", "stow_checkpoint_resolve"} {
		r := bloodMCPRawCall(t, f.process, tool, map[string]any{"workspace_id": f.wid, "request_key": "key"})
		if !r.IsError || strings.Contains(toolResultText(r), cp) {
			t.Errorf("returned foreign receipt for %s", tool)
		}
	}
}

func TestBloodRegistryAdoptAtCapacity(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "abc"})
	cp := bloodCheckpointID(t, dir, id)
	base := t.TempDir()
	doc := filepath.Join(base, "doc")
	bloodRunWorkspaceOK(t, "workspace", "handoff", "--id", id, "--registry-dir", dir, "--checkpoint-id", cp, "--archive", filepath.Join(base, "bundle"), "--output", doc)
	dest, _ := prepareBloodWorkspaceFiles(t, map[string]string{"other": "xyz"})
	bloodMust(t, stow.SetRegistryPolicy(dest, stow.RegistryPolicy{Version: 1, MaxWorkspaces: 1}), "fill registry")
	root := filepath.Join(base, "restored")
	bloodRunWorkspaceFailContains(t, "bound", "workspace", "adopt", "--handoff", doc, "--root", root, "--registry-dir", dest)
	registryAbsent(t, root)
	registryAbsent(t, filepath.Join(dest, "checkpoints", cp))
}

func TestBloodRegistryPolicyCase(t *testing.T) {
	dir, id := prepareBloodWorkspaceFiles(t, map[string]string{"data": "abc"})
	bloodCheckpointID(t, dir, id)
	for _, raw := range []string{`{"VERSION":1,"MAX_CHECKPOINTS":1}`, `{"version":1,"Max_Checkpoints":1,"unknown":true}`, `{"version":1,"max_checkpoints":0,"MAX_CHECKPOINTS":1}`} {
		bloodMust(t, os.WriteFile(filepath.Join(dir, ".stow", "policy.json"), []byte(raw), 0600), "write policy")
		p, err := stow.GetRegistryPolicy(dir)
		bloodMust(t, err, "Go policy")
		bloodCheck(t, p.MaxCheckpoints == 1, "Go cap: %+v", p)
		if _, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", id, "--registry-dir", dir); err == nil {
			t.Errorf("ignored %s", raw)
		}
	}
}

func TestBloodRegistryAbsoluteRoots(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	binary, err := filepath.Abs(binary)
	bloodMust(t, err, "resolve binary")
	dir, base := t.TempDir(), t.TempDir()
	raw, err := json.Marshal(map[string]any{"version": 1, "root": "work", "working_directory": "src", "registry_dir": dir})
	bloodMust(t, err, "encode")
	bloodMust(t, os.WriteFile(filepath.Join(base, "task.json"), raw, 0600), "manifest")
	run := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"workspace"}, args...)...)
		cmd.Dir = base
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", args[0], err, out)
		}
		var r registryResponse
		bloodDecodeJSONLine(t, string(out), &r)
		if args[0] == "checkpoint" {
			return r.CP
		}
		return r.ID
	}
	id := run("prepare", "--manifest", "task.json")
	cp := run("checkpoint", "--registry-dir", dir, "--id", id)
	restored := run("restore", "--registry-dir", dir, "--root", "restored", "--checkpoint-id", cp)
	bloodRunWorkspaceOK(t, "workspace", "prune", "--registry-dir", dir)
	for wid, name := range map[string]string{id: "work", restored: "restored"} {
		raw, err := os.ReadFile(filepath.Join(dir, wid+".json"))
		bloodMust(t, err, "registration after prune from different cwd")
		var record workspace.Entry
		bloodMust(t, json.Unmarshal(raw, &record), "decode registration")
		if !filepath.IsAbs(record.Dir) || !filepath.IsAbs(record.WorkingDirectory) {
			t.Errorf("relative registration: %+v", record)
		}
		root, err := os.Stat(filepath.Join(base, name))
		bloodMust(t, err, "root")
		stored, err := os.Stat(record.Dir)
		bloodMust(t, err, "registered path")
		bloodCheck(t, os.SameFile(root, stored), "wrong root for %s", wid)
	}
}

// A malformed field, even after a valid seed, must not become a partial success.
func TestBloodPrepareManifestAdmission(t *testing.T) {
	for _, extra := range []string{
		`"inputs":{}`, `"inputs":null`, `"inputs":[null]`, `"inputs":[{}]`,
		`"inputs":[{"source":"seed"}]`, `"inputs":[{"source":"seed","destination":"."}]`,
		`"inputs":[{"source":"seed","destination":false}]`,
		`"inputs":[{"source":"seed","destination":"keep"},{"destination":"lost"}]`,
		`"inputs":[{"source":"seed","destination":"keep","dest":"lost"}]`,
		`"inputs":[{"source":"seed","SOURCE":"seed","destination":"keep"}]`,
		`"ttl_seconds":-1`, `"ttl_seconds":"60"`, `"ttl_seconds":9223372037`,
		`"working_directory":true`, `"working_directory":".stow"`, `"team":5`, `"team":".hidden"`,
		`"include_sensitive_inputs":"false"`, `"sensitive_paths":true`, `"max_bytes":null`,
		`"max_multipart_uploads":1`, `"max_multipart_uploads":0`, `"max_objects":1,"MAX_OBJECTS":0`,
		`"max_bytes":1,"max_\u0062ytes":0`, `"ttlSeconds":12`, `"inputs":[],"inputs":[]`,
		`"inputs":[]} {`, `"inputs":[],`,
	} {
		t.Run(extra, func(t *testing.T) {
			reg := filepath.Join(t.TempDir(), "registry")
			path, root := registryTask(t, reg, "", nil)
			raw, err := os.ReadFile(path)
			bloodMust(t, err, "read task")
			task := strings.TrimSuffix(string(raw), "}") + "," + extra + "}"
			bloodMust(t, os.WriteFile(path, []byte(task), 0600), "write task")
			bloodMust(t, os.WriteFile(filepath.Join(filepath.Dir(path), "seed"), []byte("seed"), 0600), "write seed")
			bloodRunWorkspaceFail(t, "workspace", "prepare", "--manifest", path)
			registryAbsent(t, root)
			registryAbsent(t, reg)
		})
	}
}

func TestBloodPrepareDirectoryAtRoot(t *testing.T) {
	for _, dest := range []any{nil, "", ".", "omitted"} {
		in := map[string]any{"Source": "src"}
		if dest != "omitted" {
			in["DESTINATION"] = dest
		}
		reg := t.TempDir()
		path, root := registryTask(t, reg, "", map[string]any{
			"INPUTS": []any{in}, "tEam": "Team-1.v2", "TTL_SECONDS": 75, "max_BYTES": 4,
		})
		src := filepath.Join(filepath.Dir(path), "src")
		bloodMust(t, os.Mkdir(src, 0700), "source directory")
		bloodMust(t, os.WriteFile(filepath.Join(src, "data"), []byte("seed"), 0600), "seed")
		var result registryResponse
		bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", path), &result)
		contents, err := os.ReadFile(filepath.Join(root, "data"))
		bloodMust(t, err, "root seed")
		bloodCheck(t, string(contents) == "seed", "seed bytes: %q", contents)
		raw, err := os.ReadFile(filepath.Join(reg, "teams", "Team-1.v2", result.ID+".json"))
		bloodMust(t, err, "team record")
		var record map[string]any
		bloodMust(t, json.Unmarshal(raw, &record), "record")
		bloodCheck(t, record["ttl_seconds"] == float64(75) && record["max_bytes"] == float64(4) &&
			record["max_multipart_uploads"] == float64(1024), "record limits: %s", raw)
	}
}

func TestBloodPrepareSourceExclusions(t *testing.T) {
	source := filepath.Join(t.TempDir(), ".env")
	bloodMust(t, os.WriteFile(source, []byte("fixture"), 0600), "seed")
	link := filepath.Join(filepath.Dir(source), "link")
	bloodMust(t, os.Symlink(source, link), "link")
	for _, mode := range []string{"skip", "include", "refuse", "link"} {
		input, policy := source, mode
		if mode == "link" {
			input, policy = link, "include"
		}
		path, root := registryTask(t, t.TempDir(), input, map[string]any{"sensitive_paths": policy})
		args := []string{"workspace", "prepare", "--manifest", path}
		if mode == "refuse" || mode == "link" {
			bloodRunWorkspaceFail(t, args...)
			registryAbsent(t, root)
			continue
		}
		var result struct {
			Excluded []string `json:"excluded_sensitive_paths"`
		}
		bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, args...), &result)
		output := filepath.Join(root, "data")
		if mode == "skip" {
			registryAbsent(t, output)
			bloodCheck(t, len(result.Excluded) == 1, "expected one exclusion: %v", result.Excluded)
		} else {
			data, err := os.ReadFile(output)
			bloodMust(t, err, "included seed")
			bloodCheck(t, string(data) == "fixture" && len(result.Excluded) == 0, "included seed: %q", data)
		}
	}
}

func TestBloodPrepareDefaultRegistry(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	path := filepath.Join(base, "task.json")
	bloodMust(t, os.WriteFile(path, []byte(`{"version":1,"root":"work"}`), 0600), "task")
	var result registryResponse
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", path), &result)
	bloodRunWorkspaceOK(t, "workspace", "resume", "--id", result.ID)
	registryAbsent(t, filepath.Join(base, result.ID+".json"))
}

func TestBloodPrepareTeamNames(t *testing.T) {
	for _, team := range []string{"two words", ".hidden", "a/b", strings.Repeat("t", 65)} {
		reg := filepath.Join(t.TempDir(), "registry")
		path, root := registryTask(t, reg, "", map[string]any{"team": team})
		bloodRunWorkspaceFail(t, "workspace", "prepare", "--manifest", path)
		bloodRunWorkspaceFail(t, "workspace", "list", "--registry-dir", reg, "--team", team)
		registryAbsent(t, root)
		registryAbsent(t, reg)
	}
}

func TestBloodPrepareBucketNames(t *testing.T) {
	for _, bucket := range []string{"ab", "Upper", "a..b", "127.0.0.1", "xn--name", strings.Repeat("x", 64)} {
		t.Run(bucket, func(t *testing.T) {
			reg := filepath.Join(t.TempDir(), "registry")
			path, root := registryTask(t, reg, "", map[string]any{"bucket": bucket})
			bloodRunWorkspaceFailContains(t, "invalid workspace bucket", "workspace", "prepare", "--manifest", path)
			registryAbsent(t, root)
			registryAbsent(t, reg)
		})
	}
	for _, bucket := range []string{"", "dev.one", strings.Repeat("x", 63)} {
		reg := t.TempDir()
		path, _ := registryTask(t, reg, "", map[string]any{"bucket": bucket})
		var prepared, resumed struct {
			ID     string `json:"workspace_id"`
			Bucket string `json:"bucket"`
		}
		bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", path), &prepared)
		bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "resume", "--id", prepared.ID, "--registry-dir", reg), &resumed)
		bloodCheck(t, prepared == resumed && prepared.Bucket != "" && (bucket == "" || prepared.Bucket == bucket),
			"requested %q, prepared %+v, resumed %+v", bucket, prepared, resumed)
	}
}
