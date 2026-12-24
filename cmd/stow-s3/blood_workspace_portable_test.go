package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

func TestBloodWorkspacePortableCheckpointRoundTrip(t *testing.T) {
	base := t.TempDir()
	registry := filepath.Join(base, "registry")
	root := filepath.Join(base, "source")
	ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root, RegistryDir: registry, Bucket: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, bucket := range []string{"secondary", "empty-bucket"} {
		if err := ws.CreateBucket(ctx, bucket); err != nil {
			t.Fatal(err)
		}
	}
	objects := []struct {
		bucket, key, body string
	}{
		{"primary", "normal.txt", "hello world"},
		{"primary", "odd?/key", "escaped"},
		{"secondary", "normal.txt", "secondary"},
		{"secondary", "odd?/key", "other escaped"},
		{"secondary", "../.env", "secret"},
	}
	for _, object := range objects {
		if _, err := ws.PutObject(ctx, object.bucket, object.key, []byte(object.body), stow.PutOptions{
			ContentType: "application/custom",
			Metadata:    map[string]string{"project": "stow"},
		}); err != nil {
			t.Fatalf("put %s/%s: %v", object.bucket, object.key, err)
		}
	}
	if err := os.Chmod(filepath.Join(root, "normal.txt"), 0o660); err != nil {
		t.Fatal(err)
	}
	wid := ws.ID()
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}

	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable")
	if err != nil {
		t.Fatalf("portable checkpoint: %v\n%s", err, output)
	}
	var captured struct {
		Version      int    `json:"version"`
		Objects      int    `json:"objects"`
		CheckpointID string `json:"checkpoint_id"`
		Bytes        int64  `json:"bytes"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, output), &captured); err != nil {
		t.Fatalf("decode checkpoint output=%q err=%v", output, err)
	}
	if captured.Version != 2 || captured.Objects != 4 || captured.CheckpointID == "" || captured.Bytes == 0 {
		t.Fatalf("captured=%+v output=%s", captured, output)
	}
	manifest, err := stow.LoadCheckpoint(registry, captured.CheckpointID)
	if err != nil {
		t.Fatalf("Go loads Blood portable manifest: %v", err)
	}
	if manifest.Version != 2 || len(manifest.Objects) != 4 || len(manifest.Payloads) != 3 || len(manifest.Buckets) != 3 {
		t.Fatalf("manifest=%+v", manifest)
	}
	if len(manifest.Excluded) != 1 || manifest.Excluded[0] != "s3://secondary/../.env" {
		t.Fatalf("excluded=%v", manifest.Excluded)
	}
	for _, object := range manifest.Objects {
		if object.ContentType != "application/custom" || object.Metadata["project"] != "stow" {
			t.Fatalf("object metadata=%+v", object)
		}
	}

	archive := filepath.Join(base, "checkpoint.tar.gz")
	if output, err := runBloodWorkspaceCLI(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive); err != nil {
		t.Fatalf("Blood export: %v\n%s", err, output)
	}
	previewFile, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := stow.PreviewCheckpointArchive(ctx, previewFile, stow.CheckpointArchiveOptions{})
	previewFile.Close()
	if err != nil || len(preview.Objects) != 4 || preview.Bytes != captured.Bytes {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	previewOutput, err := runBloodWorkspaceCLI(t, "workspace", "preview", "--archive", archive)
	if err != nil || !strings.Contains(previewOutput, "\"objects\":[") || !strings.Contains(previewOutput, "\"primary_bucket\":\"primary\"") {
		t.Fatalf("Blood preview=%s err=%v", previewOutput, err)
	}

	remote := filepath.Join(base, "remote-registry")
	imported, err := runBloodWorkspaceCLI(t, "workspace", "import", "--archive", archive, "--registry-dir", remote)
	if err != nil {
		t.Fatalf("Blood import: %v\n%s", err, imported)
	}
	destination := filepath.Join(base, "restored")
	restoredOutput, err := runBloodWorkspaceCLI(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", destination, "--registry-dir", remote)
	if err != nil {
		t.Fatalf("Blood restore: %v\n%s", err, restoredOutput)
	}
	var restored struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, restoredOutput), &restored); err != nil || restored.WorkspaceID == "" {
		t.Fatalf("restore output=%s err=%v", restoredOutput, err)
	}
	reopened, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: remote}, restored.WorkspaceID)
	if err != nil {
		t.Fatalf("Go resumes Blood-restored workspace: %v", err)
	}
	defer reopened.Close()
	for _, object := range objects {
		if object.key == "../.env" {
			continue
		}
		got, err := reopened.HeadObject(ctx, object.bucket, object.key)
		if err != nil {
			t.Fatalf("restored head %s/%s: %v", object.bucket, object.key, err)
		}
		if got.ContentType != "application/custom" || got.Metadata["project"] != "stow" {
			t.Fatalf("restored metadata %s/%s=%+v", object.bucket, object.key, got)
		}
	}
	buckets, err := reopened.ListBuckets(ctx)
	if err != nil || len(buckets) != 3 {
		t.Fatalf("restored buckets=%v err=%v", buckets, err)
	}
	info, err := os.Stat(filepath.Join(destination, "normal.txt"))
	if err != nil || info.Mode().Perm() != 0o660 {
		t.Fatalf("restored mode=%v err=%v", info.Mode(), err)
	}
}

func TestBloodWorkspacePortableSensitiveAndChecksum(t *testing.T) {
	base := t.TempDir()
	registry := filepath.Join(base, "registry")
	root := filepath.Join(base, "source")
	ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root, RegistryDir: registry, Bucket: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ws.CreateBucket(ctx, "secondary"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PutObject(ctx, "primary", "checksum.txt", []byte("hello world"), stow.PutOptions{ContentType: "application/custom", Metadata: map[string]string{"project": "stow"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PutObject(ctx, "secondary", "../.env", []byte("secret"), stow.PutOptions{ContentType: "text/plain"}); err != nil {
		t.Fatal(err)
	}
	wid := ws.ID()
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, ".stow", "index.json")
	rawIndex, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var index map[string]any
	if err := json.Unmarshal(rawIndex, &index); err != nil {
		t.Fatal(err)
	}
	buckets := index["buckets"].(map[string]any)
	primary := buckets["primary"].(map[string]any)
	entry := primary["checksum.txt"].(map[string]any)
	entry["checksum_algorithm"] = "CRC64NVME"
	entry["checksum_value"] = "jSnVw/bqjr4="
	updated, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, updated, 0o600); err != nil {
		t.Fatal(err)
	}

	output, err := runBloodWorkspaceCLI(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable", "--include-sensitive")
	if err != nil {
		t.Fatalf("portable sensitive capture: %v\n%s", err, output)
	}
	var captured struct {
		Version      int    `json:"version"`
		Objects      int    `json:"objects"`
		CheckpointID string `json:"checkpoint_id"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, output), &captured); err != nil || captured.Version != 2 || captured.Objects != 2 {
		t.Fatalf("captured=%+v output=%s err=%v", captured, output, err)
	}
	manifest, err := stow.LoadCheckpoint(registry, captured.CheckpointID)
	if err != nil {
		t.Fatal(err)
	}
	foundChecksum := false
	for _, object := range manifest.Objects {
		if object.Bucket == "primary" && object.Key == "checksum.txt" {
			foundChecksum = object.ChecksumAlgorithm == "CRC64NVME" && object.ChecksumValue == "jSnVw/bqjr4=" && object.ChecksumType == "FULL_OBJECT"
		}
	}
	if !foundChecksum || len(manifest.Payloads) != 1 {
		t.Fatalf("manifest=%+v", manifest)
	}

	archive := filepath.Join(base, "sensitive.tar.gz")
	if output, err := runBloodWorkspaceCLI(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive); err == nil {
		t.Fatalf("export accepted sensitive object: %s", output)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive, "--include-sensitive"); err != nil {
		t.Fatalf("export sensitive: %v\n%s", err, output)
	}
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := stow.PreviewCheckpointArchive(ctx, file, stow.CheckpointArchiveOptions{})
	file.Close()
	if err != nil || len(preview.SensitivePaths) != 1 || preview.SensitivePaths[0] != "s3://secondary/../.env" {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	remote := filepath.Join(base, "remote")
	if output, err := runBloodWorkspaceCLI(t, "workspace", "import", "--archive", archive, "--registry-dir", remote); err == nil {
		t.Fatalf("import accepted sensitive object: %s", output)
	}
	if output, err := runBloodWorkspaceCLI(t, "workspace", "import", "--archive", archive, "--registry-dir", remote, "--include-sensitive"); err != nil {
		t.Fatalf("import sensitive: %v\n%s", err, output)
	}
	destination := filepath.Join(base, "restored")
	restoredOutput, err := runBloodWorkspaceCLI(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", destination, "--registry-dir", remote)
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, restoredOutput)
	}
	var restored struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, restoredOutput), &restored); err != nil {
		t.Fatal(err)
	}
	reopened, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: remote}, restored.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.HeadObject(ctx, "primary", "checksum.txt")
	if err != nil || got.ContentType != "application/custom" || got.Metadata["project"] != "stow" {
		t.Fatalf("restored checksum object=%+v err=%v", got, err)
	}
	env, err := reopened.GetObject(ctx, "secondary", "../.env")
	if err != nil || string(env.Data) != "secret" {
		t.Fatalf("restored sensitive object=%+v err=%v", env, err)
	}
	manifestPath := filepath.Join(remote, "checkpoints", captured.CheckpointID, "manifest.json")
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(rawManifest), "jSnVw/bqjr4=", "AAAAAAAAAAA=", 1)
	if err := os.WriteFile(manifestPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	rejectedRoot := filepath.Join(base, "rejected")
	if output, err := runBloodWorkspaceCLI(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", rejectedRoot, "--registry-dir", remote); err == nil {
		t.Fatalf("restore accepted invalid checksum: %s", output)
	}
	if _, err := os.Stat(rejectedRoot); !os.IsNotExist(err) {
		t.Fatalf("invalid checksum restore created destination: %v", err)
	}
}
