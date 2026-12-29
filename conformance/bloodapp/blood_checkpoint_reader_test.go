//go:build darwin || linux

package bloodapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readerLeaseCheck(t *testing.T, registry, wid, id string, held bool) {
	t.Helper()
	for name, key := range map[string]string{"readers": wid, "checkpoint-locks": id} {
		f, err := os.Open(filepath.Join(registry, ".stow", name, "capture-locks", key+".lock"))
		bloodMust(t, err, "open lease")
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		bloodMust(t, f.Close(), "release probe")
		if held && !errors.Is(err, syscall.EWOULDBLOCK) || !held && err != nil {
			t.Errorf("%s: want held=%v, exclusive lock: %v", name, held, err)
		}
	}
}

func readerCommand(t *testing.T, registry, wid, id, request string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--resources-only", "--checkpoint-id", id)
	cmd.Stdin = strings.NewReader(request)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	return out, err
}

func TestBloodCheckpointReaderSetupRefusals(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	manifest := filepath.Join(registry, "checkpoints", id, "manifest.json")
	refuse := func(reason string) {
		out, err := readerCommand(t, registry, wid, id, "")
		if err == nil || len(out) != 0 {
			t.Errorf("accepted %s", reason)
		}
		readerLeaseCheck(t, registry, wid, id, false)
	}
	_, err := readerCommand(t, registry, wid, id, "")
	bloodMust(t, err, "valid attachment")
	bloodMust(t, os.Chmod(manifest, 0644), "change manifest mode")
	refuse("0644 manifest")
	bloodMust(t, os.Chmod(manifest, 0600), "restore mode")
	bloodMust(t, os.WriteFile(filepath.Join(registry, wid+".json"), []byte("{}"), 0600), "corrupt registration")
	refuse("empty registration")
}

func TestBloodCheckpointReaderBudgets(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	manifest := filepath.Join(registry, "checkpoints", id, "manifest.json")
	raw, err := os.ReadFile(manifest)
	bloodMust(t, err, "read manifest")
	var doc stow.CheckpointManifest
	bloodMust(t, json.Unmarshal(raw, &doc), "decode manifest")
	file := doc.Files[0]
	doc.Files = nil
	doc.Version = 1
	doc.PrimaryBucket = ""
	doc.Buckets = nil
	doc.Objects = nil
	doc.Payloads = nil
	doc.WorkingDirectory = ""
	dir := strings.Repeat("d", 200) + "/" + strings.Repeat("e", 200) + "/"
	write := func(n int) {
		for i := len(doc.Files); i < n; i++ {
			file.Path = fmt.Sprintf("%s%04d%s", dir, i, strings.Repeat("x", 240))
			doc.Files = append(doc.Files, file)
		}
		raw, err = json.Marshal(doc)
		bloodMust(t, err, "encode manifest")
		if len(raw) >= 4<<20 {
			t.Fatal("fixture exceeds raw limit")
		}
		bloodMust(t, os.WriteFile(manifest, raw, 0600), "write manifest")
	}
	write(100)
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/tree/v1/" + base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSuffix(dir, "/")))
	checkReaderPages(t, registry, uri, doc)
	// 256 bytes per entry plus full path, basename and digest. Raw JSON fits.
	write(3600)
	if _, err := readerCommand(t, registry, wid, id, ""); err == nil {
		t.Error("accepted over-budget index")
	}
}

func checkReaderPages(t *testing.T, registry, uri string, doc stow.CheckpointManifest) {
	t.Helper()
	seen := 0
	for uri != "" && seen < len(doc.Files) {
		request := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":%q}}`+"\n", uri)
		out, err := readerCommand(t, registry, doc.WorkspaceID, doc.ID, request)
		bloodMust(t, err, "directory read")
		if len(out) > 256<<10 {
			t.Errorf("encoded page has %d bytes", len(out))
		}
		var reply struct {
			Result struct{ Contents []struct{ Text string } }
		}
		bloodMust(t, json.Unmarshal(out, &reply), "decode result")
		if len(reply.Result.Contents) != 1 {
			t.Fatal("missing contents")
		}
		var page struct {
			Entries []struct{ Path string }
			Page    struct {
				Next   string `json:"next_uri"`
				Count  int
				Offset int
			}
		}
		bloodMust(t, json.Unmarshal([]byte(reply.Result.Contents[0].Text), &page), "decode page")
		if page.Page.Offset != seen || page.Page.Count != len(page.Entries) || page.Page.Count == 0 {
			t.Fatal("invalid continuation")
		}
		for _, entry := range page.Entries {
			if seen >= len(doc.Files) || entry.Path != doc.Files[seen].Path {
				t.Fatal("missing or repeated entry")
			}
			seen++
		}
		uri = page.Page.Next
	}
	if seen != len(doc.Files) || uri != "" {
		t.Fatal("incomplete listing")
	}
}

func TestBloodCheckpointReaderResourceOnly(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	out, err := readerCommand(t, registry, wid, id, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"stow_workspace_inspect","arguments":{}}}`+"\n")
	bloodMust(t, err, "resources-only tool refusal")
	if !strings.Contains(string(out), `"error"`) || strings.Contains(string(out), `"result"`) {
		t.Error("resources-only tool dispatched")
	}
	if _, err := readerCommand(t, registry, wid, id, strings.Repeat("x", (4<<20)+1)); err == nil {
		t.Error("accepted oversized partial frame")
	}
}

func TestBloodCheckpointReaderRoutes(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	base := "stow://workspaces/" + wid + "/checkpoints/" + id + "/"
	const guide = "stow://guides/checkpoints/v1"
	for _, transport := range []string{"stdio", "http"} {
		for _, only := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/resourcesOnly=%t", transport, only), func(t *testing.T) {
				args := []string{"--workspace-files", "--checkpoint-id", id}
				if only {
					args = append(args, "--resources-only")
				}
				var p *bloodMCPSession
				if transport == "stdio" {
					p = connectBloodWorkspaceMCP(t, registry, wid, args...)
					defer p.close(t)
				} else {
					command := []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0"}
					p = connectBloodHTTPSession(t, startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), append(command, args...)))
					defer p.session.Close()
				}
				for _, route := range []string{"v1", "tree/v1/Lg", "files/YS50eHQ", "ranges/v1/YS50eHQ/1/2"} {
					if bloodCheckpointRead(t, p, base+route) == "" {
						t.Fatalf("empty %s", route)
					}
				}
				denied := []string{guide + "?x", "stow://unknown/v1", base + "v1#x", "stow://workspaces/" + wid + "/v1"}
				if only {
					denied = append(denied, guide)
				} else {
					if bloodCheckpointRead(t, p, guide) == "" {
						t.Fatal("missing guide")
					}
					tools, err := p.session.ListTools(p.ctx, nil)
					if err != nil || len(tools.Tools) == 0 {
						t.Fatalf("normal tools unavailable: %v", err)
					}
				}
				for _, uri := range denied {
					got, err := p.session.ReadResource(p.ctx, &mcp.ReadResourceParams{URI: uri})
					if got != nil || err == nil {
						t.Errorf("accepted %q", uri)
					}
				}
			})
		}
	}
}
