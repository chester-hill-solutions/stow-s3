//go:build darwin || linux

package bloodapp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBloodRegistryMissingMetadata(t *testing.T) {
	ref := registryOverlapHandoff(t)
	for _, name := range []string{"checkpoints", ".stow", "capture-locks"} {
		for _, verb := range []string{"prepare", "adopt"} {
			t.Run(name+"/"+verb, func(t *testing.T) {
				dir := t.TempDir()
				alias := filepath.Join(t.TempDir(), "alias")
				bloodMust(t, os.Symlink(filepath.Dir(dir), alias), "registry alias")
				root := filepath.Join(alias, filepath.Base(dir), name)
				args := []string{"workspace", verb, "--handoff", ref, "--registry-dir", dir, "--root", root}
				if verb == "prepare" {
					p, _ := registryTask(t, dir, ref, map[string]any{"root": root})
					args = []string{"workspace", verb, "--manifest", p}
				}
				out, err := runBloodWorkspaceCLI(t, args...)
				registryAbsent(t, root)
				bloodCheck(t, err != nil && strings.Contains(out, "reserved"), "missing reservation: %v %s", err, out)
				bloodCheck(t, len(registryInventory(t, dir)) == 0, "published before refusal")
			})
		}
	}
}

func TestBloodRegistryEscapingLink(t *testing.T) {
	for _, mode := range []string{"direct", "through", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, root, _ := expiredRegistry(t)
			outside := t.TempDir()
			link := filepath.Join(root, "link")
			bloodMust(t, os.Symlink(outside, link), "link out")
			bloodMust(t, os.Mkdir(filepath.Join(outside, "sub"), 0700), "external parent")
			child := filepath.Join(link, "sub", "child")
			if mode == "direct" || mode == "legacy" {
				child = filepath.Join(link, "child")
			}
			if mode != "legacy" {
				p, _ := registryTask(t, dir, "", map[string]any{"root": child})
				bloodRunWorkspaceFail(t, "workspace", "prepare", "--manifest", p)
				registryAbsent(t, child)
				return
			}
			p, _ := registryTask(t, dir, "", map[string]any{"root": filepath.Join(outside, "child")})
			var r registryResponse
			bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, "workspace", "prepare", "--manifest", p), &r)
			rewriteBloodWorkspaceRecord(t, dir, r.ID, func(m map[string]any) { m["dir"] = child })
			for _, target := range []string{id, r.ID} {
				bloodRunWorkspaceFailContains(t, "overlapping", "workspace", "destroy", "--id", target, "--registry-dir", dir)
			}
			_, err := os.Stat(filepath.Join(child, ".stow", "manifest.json"))
			bloodMust(t, err, "preserve child via registered path")
		})
	}
}

func TestBloodRegistryAdmissionOverlapRace(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	dir := t.TempDir()
	parent := filepath.Join(t.TempDir(), "parent")
	child := filepath.Join(parent, "child")
	seed := filepath.Join(t.TempDir(), "seed")
	bloodMust(t, os.WriteFile(seed, []byte("parent"), 0600), "seed")
	// Stop the first builder after mkdir but before its final copy. Give a
	// competing builder a chance to publish the child in that interval.
	var inputs []map[string]string
	for i := range 512 {
		inputs = append(inputs, map[string]string{"source": seed, "destination": fmt.Sprintf("files/%d", i)})
	}
	inputs = append(inputs, map[string]string{"source": seed, "destination": "child/from-parent"})
	p, _ := registryTask(t, dir, "", map[string]any{"root": parent, "inputs": inputs})
	c, _ := registryTask(t, dir, seed, map[string]any{"root": child})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "workspace", "prepare", "--manifest", p)
	bloodMust(t, cmd.Start(), "start parent")
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	for ctx.Err() == nil {
		if _, err := os.Stat(parent); err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	bloodMust(t, cmd.Process.Signal(syscall.SIGSTOP), "pause parent")
	registryAbsent(t, child)
	done := make(chan registryAttempt, 1)
	go func() {
		out, err := runBloodWorkspaceCLI(t, "workspace", "prepare", "--manifest", c)
		done <- registryAttempt{child, out, err}
	}()
	var result registryAttempt
	select {
	case result = <-done:
	case <-time.After(500 * time.Millisecond):
	}
	bloodMust(t, cmd.Process.Signal(syscall.SIGCONT), "resume parent")
	err := cmd.Wait()
	if result.root == "" {
		result = <-done
	}
	if result.err == nil {
		registryAbsent(t, filepath.Join(child, "from-parent"))
	}
	bloodMust(t, err, "parent should retain its reservation")
	bloodCheck(t, result.err != nil && strings.Contains(result.out, "overlapping"), "child: %v %s", result.err, result.out)
	entries, err := os.ReadDir(child)
	bloodMust(t, err, "inspect winner")
	bloodCheck(t, len(entries) == 1 && entries[0].Name() == "from-parent", "loser wrote into winner: %v", entries)
	data, err := os.ReadFile(filepath.Join(child, "from-parent"))
	bloodMust(t, err, "read winning seed")
	bloodCheck(t, string(data) == "parent", "winner's input changed")
	records := registryInventory(t, dir)
	bloodCheck(t, len(records) == 1, "expected one registration")
	id := strings.TrimSuffix(filepath.Base(records[0]), ".json")
	bloodCheck(t, cleanupResult(t, dir, id, "list").Readable, "winner lost its root")
}
