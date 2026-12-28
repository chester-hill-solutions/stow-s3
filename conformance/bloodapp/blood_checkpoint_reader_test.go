//go:build darwin || linux

package bloodapp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func TestBloodCheckpointReaderIntegrity(t *testing.T) {
	data := strings.Repeat("x", 65535) + "AB" + strings.Repeat("y", 65536)
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": data, "b.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	p := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only", "--checkpoint-id", id)
	defer p.close(t)
	base := "stow://workspaces/" + wid + "/checkpoints/" + id + "/"
	uri := base + "ranges/v1/YS50eHQ/65535/2"
	check := func() {
		if got := bloodCheckpointRead(t, p, uri); !strings.Contains(got, `"text":"AB"`) {
			t.Fatalf("cross-block range %s", got)
		}
	}
	refuse := func(reason string) {
		result, err := p.session.ReadResource(p.ctx, &mcp.ReadResourceParams{URI: uri})
		if err == nil || result != nil {
			t.Errorf("returned bytes after %s", reason)
		}
	}
	check()
	if got := bloodCheckpointRead(t, p, base+"files/Yi50eHQ"); got != "saved" {
		t.Fatal(got)
	}
	if got := bloodCheckpointRead(t, p, base+"ranges/v1/YS50eHQ/131073/1"); !strings.Contains(got, `"length":0`) {
		t.Fatal(got)
	}
	dir := filepath.Join(registry, "checkpoints", id)
	payload := filepath.Join(dir, "files", "a.txt")
	bloodMust(t, os.Chmod(payload, 0777), "unexpected mode")
	refuse("payload mode changed")
	bloodMust(t, os.WriteFile(payload, []byte(data[:len(data)-1]+"z"), 0400), "damage last byte")
	bloodMust(t, os.Chmod(payload, 0400), "restore mode")
	refuse("corruption outside window")
	bloodMust(t, os.Chmod(payload, 0600), "unlock")
	bloodMust(t, os.WriteFile(payload, []byte(data), 0400), "restore")
	bloodMust(t, os.Chmod(payload, 0400), "restore mode")
	check()
	bloodMust(t, os.Rename(dir, dir+".old"), "move checkpoint")
	bloodMust(t, os.Mkdir(dir, 0700), "replace root")
	for _, name := range []string{"files", "manifest.json"} {
		bloodMust(t, os.Rename(filepath.Join(dir+".old", name), filepath.Join(dir, name)), "reuse original children")
	}
	refuse("checkpoint root replaced")
}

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

func waitForCheckpointExpiry(t *testing.T, expiry time.Time) {
	t.Helper()
	if remaining := time.Until(expiry); remaining < 4*time.Minute || remaining > 5*time.Minute {
		t.Fatalf("unexpected reader lifetime %s", remaining)
	}
	select {
	case <-time.After(time.Until(expiry.Add(2 * time.Second))):
	case <-t.Context().Done():
		t.Fatal("expiry check cancelled")
	}
}

func TestBloodCheckpointReaderIdle(t *testing.T) {
	if os.Getenv("STOW_TEST_READER_EXPIRY") != "1" {
		t.Skip("opt in to five-minute idle expiry")
	}
	t.Parallel()
	for i := range 3 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
			id := bloodCheckpointID(t, registry, wid)
			cmd := exec.CommandContext(t.Context(), os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--workspace-files", "--resources-only", "--checkpoint-id", id)
			in, err := cmd.StdinPipe()
			bloodMust(t, err, "stdin")
			out, err := cmd.StdoutPipe()
			bloodMust(t, err, "stdout")
			bloodMust(t, cmd.Start(), "start")
			defer func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			lines := bufio.NewScanner(out)
			read := func() string {
				_, err := fmt.Fprintf(in, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"resources/read\",\"params\":{\"uri\":\"stow://workspaces/%s/checkpoints/%s/v1\"}}\n", wid, id)
				bloodMust(t, err, "request")
				if !lines.Scan() {
					t.Fatalf("reader exited: %v", lines.Err())
				}
				return lines.Text()
			}
			var reply struct {
				Result struct{ Contents []struct{ Text string } }
			}
			bloodMust(t, json.Unmarshal([]byte(read()), &reply), "overview")
			if len(reply.Result.Contents) != 1 {
				t.Fatal("missing overview")
			}
			var overview struct {
				Expires time.Time `json:"expires_at"`
			}
			bloodMust(t, json.Unmarshal([]byte(reply.Result.Contents[0].Text), &overview), "expiry")
			readerLeaseCheck(t, registry, wid, id, true)
			bloodCheckpointID(t, registry, wid)
			if _, err := runBloodWorkspaceCLI(t, "workspace", "destroy", "--id", wid, "--registry-dir", registry); err == nil {
				t.Fatal("removed active reader")
			}
			waitForCheckpointExpiry(t, overview.Expires)
			readerLeaseCheck(t, registry, wid, id, false)
			if got := read(); !strings.Contains(got, `"error"`) || strings.Contains(got, `"result"`) {
				t.Fatal("expired read returned data")
			}
			checkFreshCheckpointReader(t, registry, wid, id)
		})
	}
}

func TestBloodCheckpointReaderHTTPIdle(t *testing.T) {
	t.Parallel()
	if os.Getenv("STOW_TEST_READER_EXPIRY") != "1" {
		t.Skip("opt in to five-minute idle expiry")
	}
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	endpoint := startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--http-addr", "127.0.0.1:0", "--workspace-files", "--resources-only", "--checkpoint-id", id})
	p := connectBloodHTTPSession(t, endpoint)
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/v1"
	var overview struct {
		Expires time.Time `json:"expires_at"`
	}
	bloodMust(t, json.Unmarshal([]byte(bloodCheckpointRead(t, p, uri)), &overview), "expiry")
	readerLeaseCheck(t, registry, wid, id, true)
	bloodMust(t, p.session.Close(), "disconnect HTTP")
	waitForCheckpointExpiry(t, overview.Expires)
	readerLeaseCheck(t, registry, wid, id, false)
	p = connectBloodHTTPSession(t, endpoint)
	defer p.session.Close()
	result, err := p.session.ReadResource(p.ctx, &mcp.ReadResourceParams{URI: uri})
	if err == nil || result != nil {
		t.Fatal("HTTP returned expired data")
	}
	checkFreshCheckpointReader(t, registry, wid, id)
}

func TestBloodCheckpointReaderLifecycle(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	args := []string{"--workspace-files", "--resources-only", "--checkpoint-id", id}
	// Fail after acquiring both leases: no handles may survive setup.
	command := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s", "--read-root", "missing"}, args...)
	if _, err := runBloodWorkspaceCLI(t, command...); err == nil {
		t.Fatal("accepted absent read root")
	}
	readerLeaseCheck(t, registry, wid, id, false)
	p := connectBloodWorkspaceMCP(t, registry, wid, args...)
	readerLeaseCheck(t, registry, wid, id, true)
	p.close(t)
	readerLeaseCheck(t, registry, wid, id, false)
	p = connectBloodWorkspaceMCP(t, registry, wid, args...)
	defer p.session.Close()
	readerLeaseCheck(t, registry, wid, id, true)
	bloodMust(t, p.cmd.Process.Kill(), "kill reader")
	_, _ = p.cmd.Process.Wait()
	readerLeaseCheck(t, registry, wid, id, false)
}

func TestBloodCheckpointReaderPrune(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	p := connectBloodWorkspaceMCP(t, registry, wid, "--workspace-files", "--resources-only", "--checkpoint-id", id)
	defer p.close(t)
	raw, err := os.ReadFile(filepath.Join(registry, wid+".json"))
	bloodMust(t, err, "workspace record")
	var record struct {
		Dir string `json:"dir"`
	}
	bloodMust(t, json.Unmarshal(raw, &record), "decode record")
	if record.Dir == "" || !strings.HasPrefix(record.Dir, filepath.Dir(registry)+string(os.PathSeparator)) {
		t.Fatal("unexpected workspace directory")
	}
	bloodMust(t, os.Rename(record.Dir, record.Dir+".moved"), "move test workspace")
	if out, err := runBloodWorkspaceCLI(t, "workspace", "prune", "--registry-dir", registry, "--include-adopted"); err != nil || !strings.Contains(out, `"removed":false`) {
		t.Fatalf("prune with reader: %v %s", err, out)
	}
	if got := bloodCheckpointRead(t, p, "stow://workspaces/"+wid+"/checkpoints/"+id+"/files/YS50eHQ"); got != "saved" {
		t.Fatal(got)
	}
}

// EOF must drain the queued read and allow immediate reattachment.
func TestBloodCheckpointReaderCloseWithRead(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": strings.Repeat("a", 131073)})
	id := bloodCheckpointID(t, registry, wid)
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/ranges/v1/YS50eHQ/65535/2"
	args := []string{"--workspace-files", "--resources-only", "--checkpoint-id", id}
	command := append([]string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s"}, args...)
	cmd := exec.CommandContext(t.Context(), os.Getenv("STOW_BLOOD_APP"), command...)
	cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":%q}}`+"\n", uri))
	output, err := cmd.Output()
	bloodMust(t, err, "read at EOF")
	if !json.Valid(output) || !strings.Contains(string(output), `\"text\":\"aa\"`) {
		t.Fatalf("incomplete response at EOF: %s", output)
	}
	readerLeaseCheck(t, registry, wid, id, false)
	p := connectBloodWorkspaceMCP(t, registry, wid, args...)
	defer p.close(t)
	if got := bloodCheckpointRead(t, p, uri); !strings.Contains(got, `"text":"aa"`) {
		t.Fatal(got)
	}
}

func TestBloodCheckpointReaderRequestDeadline(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	args := []string{"--workspace-files", "--resources-only", "--checkpoint-id", id}
	uri := "stow://workspaces/" + wid + "/checkpoints/" + id + "/files/YS50eHQ"
	p := connectBloodWorkspaceMCP(t, registry, wid, append(args, "--timeout", "1ns")...)
	result, err := p.session.ReadResource(p.ctx, &mcp.ReadResourceParams{URI: uri})
	p.close(t)
	if result != nil || err == nil {
		t.Error("returned saved bytes after request deadline")
	}
	command := []string{"mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "1ns", "--http-addr", "127.0.0.1:0"}
	web := connectBloodHTTPSession(t, startBloodMCPHTTPProcess(t, os.Getenv("STOW_BLOOD_APP"), append(command, args...)))
	defer web.session.Close()
	result, err = web.session.ReadResource(web.ctx, &mcp.ReadResourceParams{URI: uri})
	if result != nil || err == nil {
		t.Error("HTTP returned saved bytes after request deadline")
	}
	slot := filepath.Join(registry, ".stow", "mcp-locks", wid+"-active-0.lock")
	if _, err := os.Stat(slot); !os.IsNotExist(err) {
		t.Errorf("expired read reached admission: %v", err)
	}
	p = connectBloodWorkspaceMCP(t, registry, wid, args...)
	defer p.close(t)
	if got := bloodCheckpointRead(t, p, uri); got != "saved" {
		t.Fatal(got)
	}
	_, err = os.Stat(slot)
	bloodMust(t, err, "live read took admission slot")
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

// Hold stdout full until the caller deadline passes. No part of the saved
// frame may start, and a later request must still use the same attachment.
func TestBloodCheckpointReaderBackpressure(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"a.txt": "saved"})
	id := bloodCheckpointID(t, registry, wid)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("STOW_BLOOD_APP"), "mcp", "--registry-dir", registry, "--workspace-id", wid, "--timeout", "250ms", "--workspace-files", "--checkpoint-id", id)
	in, err := cmd.StdinPipe()
	bloodMust(t, err, "stdin")
	out, writer, err := os.Pipe()
	bloodMust(t, err, "pipe")
	defer out.Close()
	defer writer.Close()
	cmd.Stdout = writer
	fd := int(writer.Fd())
	bloodMust(t, syscall.SetNonblock(fd, true), "nonblocking pipe")
	padding := make([]byte, 512)
	filled := 0
	for {
		n, err := syscall.Write(fd, padding)
		if errors.Is(err, syscall.EAGAIN) {
			break
		}
		bloodMust(t, err, "fill pipe")
		filled += n
	}
	bloodMust(t, syscall.SetNonblock(fd, false), "blocking pipe")
	bloodMust(t, cmd.Start(), "start")
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	bloodMust(t, writer.Close(), "close parent writer")
	request := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"stow://workspaces/%s/checkpoints/%s/files/YS50eHQ"}}`+"\n", wid, id)
	_, err = io.WriteString(in, request)
	bloodMust(t, err, "read")
	select {
	case <-time.After(time.Second):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	readerLeaseCheck(t, registry, wid, id, true)
	_, err = io.CopyN(io.Discard, out, int64(filled))
	bloodMust(t, err, "drain padding")
	lines := bufio.NewScanner(out)
	if !lines.Scan() || !strings.Contains(lines.Text(), `"error"`) || strings.Contains(lines.Text(), `"saved"`) {
		t.Errorf("late reply: %s", lines.Text())
	}
	_, err = io.WriteString(in, request)
	bloodMust(t, err, "second read")
	if !lines.Scan() || !strings.Contains(lines.Text(), `"saved"`) {
		t.Fatal("request expiry retired the attachment")
	}
}
