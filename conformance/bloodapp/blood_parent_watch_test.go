package bloodapp

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func bloodReadyThenWatchParent(t *testing.T, binary string, readyPrefix string, args ...string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	stdout, err := cmd.StdoutPipe()
	bloodMust(t, err, "stdout pipe")
	bloodMust(t, cmd.Start(), "start blood app")
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	scanner := bufio.NewScanner(stdout)
	ready := make(chan struct{})
	go func() {
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), readyPrefix) {
				close(ready)
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("blood app did not become ready")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blood app did not stop after its parent exited")
	}
}

func bloodShortLivedParent(t *testing.T) int {
	t.Helper()
	parent := exec.Command("sleep", "0.3")
	bloodMust(t, parent.Start(), "start parent")
	pid := parent.Process.Pid
	go func() { _ = parent.Wait() }()
	return pid
}

func TestBloodServeExitsWhenParentGone(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	pid := bloodShortLivedParent(t)
	bloodReadyThenWatchParent(t, binary, "STOW_READY ",
		"serve", "--port", "0", "--backend", "memory", "--parent-pid", strconv.Itoa(pid))
}

func TestBloodWorkspaceServeExitsWhenParentGone(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	pid := bloodShortLivedParent(t)
	bloodReadyThenWatchParent(t, binary, "{",
		"workspace", "serve", "--id", wid, "--registry-dir", registry, "--parent-pid", strconv.Itoa(pid))
}
