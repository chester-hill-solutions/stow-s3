package bloodapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

type bloodPortableObject struct {
	bucket, key, body string
}

func bloodPortableObjects() []bloodPortableObject {
	return []bloodPortableObject{
		{"primary", "normal.txt", "hello world"},
		{"primary", "odd?/key", "escaped"},
		{"secondary", "normal.txt", "secondary"},
		{"secondary", "odd?/key", "other escaped"},
		{"secondary", "../.env", "secret"},
	}
}

func bloodPortableCreateBuckets(t *testing.T, ctx context.Context, ws *stow.Workspace, buckets []string) {
	t.Helper()
	for _, bucket := range buckets {
		bloodMust(t, ws.CreateBucket(ctx, bucket), "create bucket "+bucket)
	}
}

func bloodPortablePutObjects(t *testing.T, ctx context.Context, ws *stow.Workspace, objects []bloodPortableObject) {
	t.Helper()
	for _, object := range objects {
		_, err := ws.PutObject(ctx, object.bucket, object.key, []byte(object.body), stow.PutOptions{
			ContentType: "application/custom",
			Metadata:    map[string]string{"project": "stow"},
		})
		bloodMust(t, err, "put "+object.bucket+"/"+object.key)
	}
}

func bloodCheckPortableMetadata(t *testing.T, objects []stow.CheckpointObject) {
	t.Helper()
	for _, object := range objects {
		bloodCheck(t, object.ContentType == "application/custom", "object metadata=%+v", object)
		bloodCheck(t, object.Metadata["project"] == "stow", "object metadata=%+v", object)
	}
}

func bloodCheckRestoredObjects(t *testing.T, ctx context.Context, ws *stow.Workspace, objects []bloodPortableObject) {
	t.Helper()
	for _, object := range objects {
		if object.key == "../.env" {
			continue
		}
		got, err := ws.HeadObject(ctx, object.bucket, object.key)
		bloodMust(t, err, "restored head "+object.key)
		bloodCheck(t, got.ContentType == "application/custom", "restored metadata=%+v", got)
		bloodCheck(t, got.Metadata["project"] == "stow", "restored metadata=%+v", got)
	}
}

func TestBloodWorkspacePortableCheckpointRoundTrip(t *testing.T) {
	base := t.TempDir()
	registry := filepath.Join(base, "registry")
	root := filepath.Join(base, "source")
	ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root, RegistryDir: registry, Bucket: "primary"})
	bloodMust(t, err, "open workspace")
	ctx := context.Background()
	bloodPortableCreateBuckets(t, ctx, ws, []string{"secondary", "empty-bucket"})
	objects := bloodPortableObjects()
	bloodPortablePutObjects(t, ctx, ws, objects)
	bloodMust(t, os.Chmod(filepath.Join(root, "normal.txt"), 0o660), "chmod restored file")
	wid := ws.ID()
	bloodMust(t, ws.Close(), "close workspace")

	output := bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable")
	var captured struct {
		Version      int    `json:"version"`
		Objects      int    `json:"objects"`
		CheckpointID string `json:"checkpoint_id"`
		Bytes        int64  `json:"bytes"`
	}
	bloodDecodeJSONLine(t, output, &captured)
	bloodCheck(t, captured.Version == 2, "captured=%+v", captured)
	bloodCheck(t, captured.Objects == 4 && captured.CheckpointID != "" && captured.Bytes != 0, "captured=%+v", captured)
	manifest, err := stow.LoadCheckpoint(registry, captured.CheckpointID)
	bloodMust(t, err, "Go loads Blood portable manifest")
	bloodCheck(t, manifest.Version == 2 && len(manifest.Objects) == 4 && len(manifest.Payloads) == 3 && len(manifest.Buckets) == 3, "manifest=%+v", manifest)
	bloodCheck(t, len(manifest.Excluded) == 1 && manifest.Excluded[0] == "s3://secondary/../.env", "excluded=%v", manifest.Excluded)
	bloodCheckPortableMetadata(t, manifest.Objects)

	archive := filepath.Join(base, "checkpoint.tar.gz")
	bloodRunWorkspaceOK(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive)
	previewFile, err := os.Open(archive)
	bloodMust(t, err, "open archive")
	preview, err := stow.PreviewCheckpointArchive(ctx, previewFile, stow.CheckpointArchiveOptions{})
	_ = previewFile.Close()
	bloodMust(t, err, "preview archive")
	bloodCheck(t, len(preview.Objects) == 4 && preview.Bytes == captured.Bytes, "preview=%+v", preview)
	previewOutput := bloodRunWorkspaceOK(t, "workspace", "preview", "--archive", archive)
	bloodCheck(t, strings.Contains(previewOutput, `"objects":[`), "Blood preview=%s", previewOutput)
	bloodCheck(t, strings.Contains(previewOutput, `"primary_bucket":"primary"`), "Blood preview=%s", previewOutput)

	remote := filepath.Join(base, "remote-registry")
	bloodRunWorkspaceOK(t, "workspace", "import", "--archive", archive, "--registry-dir", remote)
	destination := filepath.Join(base, "restored")
	restoredOutput := bloodRunWorkspaceOK(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", destination, "--registry-dir", remote)
	var restored struct {
		WorkspaceID string `json:"workspace_id"`
	}
	bloodDecodeJSONLine(t, restoredOutput, &restored)
	bloodCheck(t, restored.WorkspaceID != "", "restore output=%s", restoredOutput)
	reopened, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: remote}, restored.WorkspaceID)
	bloodMust(t, err, "Go resumes Blood-restored workspace")
	defer reopened.Close()
	bloodCheckRestoredObjects(t, ctx, reopened, objects)
	buckets, err := reopened.ListBuckets(ctx)
	bloodMust(t, err, "list restored buckets")
	bloodCheck(t, len(buckets) == 3, "restored buckets=%v", buckets)
	info, err := os.Stat(filepath.Join(destination, "normal.txt"))
	bloodMust(t, err, "stat restored mode")
	bloodCheck(t, info.Mode().Perm() == 0o660, "restored mode=%v", info.Mode())
}

func bloodCheckPortableChecksumObject(t *testing.T, objects []stow.CheckpointObject) {
	t.Helper()
	found := false
	for _, object := range objects {
		if object.Bucket != "primary" || object.Key != "checksum.txt" {
			continue
		}
		found = object.ChecksumAlgorithm == "CRC64NVME" && object.ChecksumValue == "jSnVw/bqjr4=" && object.ChecksumType == "FULL_OBJECT"
	}
	bloodCheck(t, found, "checksum object missing")
}

func TestBloodWorkspacePortableSensitiveAndChecksum(t *testing.T) {
	base := t.TempDir()
	registry := filepath.Join(base, "registry")
	root := filepath.Join(base, "source")
	ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{Dir: root, RegistryDir: registry, Bucket: "primary"})
	bloodMust(t, err, "open workspace")
	ctx := context.Background()
	bloodMust(t, ws.CreateBucket(ctx, "secondary"), "create secondary")
	_, err = ws.PutObject(ctx, "primary", "checksum.txt", []byte("hello world"), stow.PutOptions{ContentType: "application/custom", Metadata: map[string]string{"project": "stow"}})
	bloodMust(t, err, "put checksum object")
	_, err = ws.PutObject(ctx, "secondary", "../.env", []byte("secret"), stow.PutOptions{ContentType: "text/plain"})
	bloodMust(t, err, "put sensitive object")
	wid := ws.ID()
	bloodMust(t, ws.Close(), "close workspace")
	indexPath := filepath.Join(root, ".stow", "index.json")
	rawIndex, err := os.ReadFile(indexPath)
	bloodMust(t, err, "read index")
	var index map[string]any
	bloodMust(t, json.Unmarshal(rawIndex, &index), "decode index")
	entry := index["buckets"].(map[string]any)["primary"].(map[string]any)["checksum.txt"].(map[string]any)
	entry["checksum_algorithm"] = "CRC64NVME"
	entry["checksum_value"] = "jSnVw/bqjr4="
	updated, err := json.Marshal(index)
	bloodMust(t, err, "encode index")
	bloodMust(t, os.WriteFile(indexPath, updated, 0o600), "write index")

	output := bloodRunWorkspaceOK(t, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable", "--include-sensitive")
	var captured struct {
		Version      int    `json:"version"`
		Objects      int    `json:"objects"`
		CheckpointID string `json:"checkpoint_id"`
	}
	bloodDecodeJSONLine(t, output, &captured)
	bloodCheck(t, captured.Version == 2 && captured.Objects == 2, "captured=%+v output=%s", captured, output)
	manifest, err := stow.LoadCheckpoint(registry, captured.CheckpointID)
	bloodMust(t, err, "load portable manifest")
	bloodCheckPortableChecksumObject(t, manifest.Objects)
	bloodCheck(t, len(manifest.Payloads) == 1, "manifest=%+v", manifest)

	archive := filepath.Join(base, "sensitive.tar.gz")
	bloodRunWorkspaceFail(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive)
	bloodRunWorkspaceOK(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive, "--include-sensitive")
	file, err := os.Open(archive)
	bloodMust(t, err, "open archive")
	preview, err := stow.PreviewCheckpointArchive(ctx, file, stow.CheckpointArchiveOptions{})
	_ = file.Close()
	bloodMust(t, err, "preview sensitive archive")
	bloodCheck(t, len(preview.SensitivePaths) == 1 && preview.SensitivePaths[0] == "s3://secondary/../.env", "preview=%+v", preview)
	remote := filepath.Join(base, "remote")
	bloodRunWorkspaceFail(t, "workspace", "import", "--archive", archive, "--registry-dir", remote)
	bloodRunWorkspaceOK(t, "workspace", "import", "--archive", archive, "--registry-dir", remote, "--include-sensitive")
	destination := filepath.Join(base, "restored")
	restoredOutput := bloodRunWorkspaceOK(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", destination, "--registry-dir", remote)
	var restored struct {
		WorkspaceID string `json:"workspace_id"`
	}
	bloodDecodeJSONLine(t, restoredOutput, &restored)
	reopened, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: remote}, restored.WorkspaceID)
	bloodMust(t, err, "resume restored workspace")
	defer reopened.Close()
	got, err := reopened.HeadObject(ctx, "primary", "checksum.txt")
	bloodMust(t, err, "head checksum object")
	bloodCheck(t, got.ContentType == "application/custom" && got.Metadata["project"] == "stow", "restored checksum object=%+v", got)
	env, err := reopened.GetObject(ctx, "secondary", "../.env")
	bloodMust(t, err, "get sensitive object")
	bloodCheck(t, string(env.Data) == "secret", "restored sensitive object=%+v", env)
	manifestPath := filepath.Join(remote, "checkpoints", captured.CheckpointID, "manifest.json")
	rawManifest, err := os.ReadFile(manifestPath)
	bloodMust(t, err, "read restored manifest")
	broken := strings.Replace(string(rawManifest), "jSnVw/bqjr4=", "AAAAAAAAAAA=", 1)
	bloodMust(t, os.WriteFile(manifestPath, []byte(broken), 0o600), "break checksum")
	rejectedRoot := filepath.Join(base, "rejected")
	bloodRunWorkspaceFail(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", rejectedRoot, "--registry-dir", remote)
	_, err = os.Stat(rejectedRoot)
	bloodCheck(t, os.IsNotExist(err), "invalid checksum restore created destination: %v", err)
}
