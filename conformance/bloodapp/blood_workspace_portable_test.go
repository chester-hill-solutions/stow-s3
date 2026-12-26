package bloodapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

type bloodPortableObject struct {
	bucket, key, body string
}

func bloodPortableObjects() []bloodPortableObject {
	return []bloodPortableObject{
		{"primary", "normal.txt", "hello world"},
		{"primary", "NORMAL.txt", "collision"},
		{"primary", "odd?/key", "escaped"},
		{"secondary", "normal.txt", "secondary"},
		{"secondary", "NORMAL.txt", "other collision"},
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
		got, err := ws.GetObject(ctx, object.bucket, object.key)
		bloodMust(t, err, "restored object "+object.key)
		bloodCheck(t, string(got.Data) == object.body, "wrong content for %s/%s: %q", object.bucket, object.key, got.Data)
		bloodCheck(t, got.ContentType == "application/custom", "restored metadata=%+v", got)
		bloodCheck(t, got.Metadata["project"] == "stow", "restored metadata=%+v", got)
	}
}

func TestBloodWorkspacePortableCheckpointRoundTrip(t *testing.T) {
	base := t.TempDir()
	registry := filepath.Join(base, "registry")
	root := filepath.Join(base, "source")
	seed := filepath.Join(base, "seed.txt")
	bloodMust(t, os.WriteFile(seed, []byte("seed"), 0o600), "write seed")
	prepared, err := stow.PrepareWorkspace(stow.PrepareOptions{
		WorkspaceOptions: stow.WorkspaceOptions{Dir: root, RegistryDir: registry, Bucket: "primary"},
		WorkingDirectory: "repo",
		Inputs:           []stow.WorkspaceInput{{Source: seed, Destination: "normal.txt"}},
	})
	bloodMust(t, err, "prepare workspace")
	ws := prepared.Workspace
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
	bloodCheck(t, captured.Objects == 6 && captured.CheckpointID != "" && captured.Bytes != 0, "captured=%+v", captured)
	manifest, err := stow.LoadCheckpoint(registry, captured.CheckpointID)
	bloodMust(t, err, "Go loads Blood portable manifest")
	bloodCheck(t, manifest.Version == 2 && len(manifest.Objects) == 6 && len(manifest.Payloads) == 5 && len(manifest.Buckets) == 3, "manifest=%+v", manifest)
	bloodCheck(t, len(manifest.Excluded) == 1 && manifest.Excluded[0] == "s3://secondary/../.env", "excluded=%v", manifest.Excluded)
	bloodCheckPortableMetadata(t, manifest.Objects)

	archive := filepath.Join(base, "checkpoint.tar.gz")
	bloodRunWorkspaceOK(t, "workspace", "export", "--checkpoint-id", captured.CheckpointID, "--registry-dir", registry, "--output", archive)
	previewFile, err := os.Open(archive)
	bloodMust(t, err, "open archive")
	preview, err := stow.PreviewCheckpointArchive(ctx, previewFile, stow.CheckpointArchiveOptions{})
	_ = previewFile.Close()
	bloodMust(t, err, "preview archive")
	bloodCheck(t, len(preview.Objects) == 6 && preview.Bytes == captured.Bytes, "preview=%+v", preview)
	previewOutput := bloodRunWorkspaceOK(t, "workspace", "preview", "--archive", archive)
	bloodCheck(t, strings.Contains(previewOutput, `"objects":[`), "Blood preview=%s", previewOutput)
	bloodCheck(t, strings.Contains(previewOutput, `"primary_bucket":"primary"`), "Blood preview=%s", previewOutput)

	remote := filepath.Join(base, "remote-registry")
	importArgs := []string{"workspace", "import", "--archive", archive, "--registry-dir", remote}
	bloodRunWorkspaceOK(t, importArgs...)
	bloodCheckCheckpointModes(t, remote, captured.CheckpointID)
	bloodRunWorkspaceOK(t, importArgs...)
	destination := filepath.Join(base, "restored")
	restoredOutput := bloodRunWorkspaceOK(t, "workspace", "restore", "--checkpoint-id", captured.CheckpointID, "--root", destination, "--registry-dir", remote)
	var restored struct {
		WorkspaceID      string `json:"workspace_id"`
		WorkingDirectory string `json:"working_directory"`
	}
	bloodDecodeJSONLine(t, restoredOutput, &restored)
	bloodCheck(t, restored.WorkspaceID != "", "restore output=%s", restoredOutput)
	reopened, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: remote}, restored.WorkspaceID)
	bloodMust(t, err, "Go resumes Blood-restored workspace")
	defer reopened.Close()
	want := filepath.Join(destination, "repo")
	bloodCheck(t, restored.WorkingDirectory == want && reopened.WorkingDirectory() == want,
		"restored working directory: CLI=%q Go=%q want=%q", restored.WorkingDirectory, reopened.WorkingDirectory(), want)
	bloodCheckRestoredObjects(t, ctx, reopened, objects)
	buckets, err := reopened.ListBuckets(ctx)
	bloodMust(t, err, "list restored buckets")
	bloodCheck(t, len(buckets) == 3, "restored buckets=%v", buckets)
	info, err := os.Stat(filepath.Join(destination, "normal.txt"))
	bloodMust(t, err, "stat restored mode")
	bloodCheck(t, info.Mode().Perm() == 0o660, "restored mode=%v", info.Mode())
}

func TestBloodWorkspaceImportPreservesExistingDestination(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "original"})
	id := bloodCheckpointID(t, registry, wid)
	archive := filepath.Join(t.TempDir(), "checkpoint.tar.gz")
	bloodRunWorkspaceOK(t, "workspace", "export", "--checkpoint-id", id, "--registry-dir", registry, "--output", archive)
	remote := t.TempDir()
	dir := filepath.Join(remote, "checkpoints", id)
	args := []string{"workspace", "import", "--archive", archive, "--registry-dir", remote}
	bloodMust(t, os.MkdirAll(dir, 0o700), "reserve another writer's checkpoint")
	bloodMust(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0o600), "write marker")
	before := migrationSnapshot(t, dir)
	bloodRunWorkspaceFail(t, args...)
	bloodCheck(t, reflect.DeepEqual(before, migrationSnapshot(t, dir)), "import modified an incomplete checkpoint")

	remote = t.TempDir()
	dir = filepath.Join(remote, "checkpoints", id)
	args[len(args)-1] = remote
	bloodRunWorkspaceOK(t, args...)
	bloodReplaceWithLink(t, filepath.Join(dir, "files", "note.txt"))
	before = migrationSnapshot(t, dir)
	bloodRunWorkspaceFail(t, args...)
	bloodCheck(t, reflect.DeepEqual(before, migrationSnapshot(t, dir)), "import rewrote a corrupt checkpoint")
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

func TestBloodWorkspaceCheckpointRejectsLinks(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	arguments := []string{"workspace", "checkpoint", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--portable"}
	source := filepath.Join(t.TempDir(), "provenance.json")
	bloodMust(t, os.WriteFile(source, []byte(`{"repositories":[]}`), 0o600), "provenance source")
	link := filepath.Join(fixture.root, ".stow", "provenance.json")
	bloodMust(t, os.Symlink(source, link), "symlink provenance")
	bloodRunWorkspaceFailContains(t, "provenance", arguments...)
	bloodMust(t, os.Remove(link), "unlink provenance")
	bloodMust(t, os.Rename(fixture.root, fixture.root+"-moved"), "move workspace root")
	bloodMust(t, os.Symlink(fixture.root+"-moved", fixture.root), "replace root with link")
	bloodRunWorkspaceFail(t, arguments...)
	bloodCheckNoPublishedCheckpoint(t, fixture.registry, fixture.workspace, "seed.txt")
}

func TestBloodWorkspaceCheckpointVerifiesPortablePayloads(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "hello"})
	ws, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	bloodMust(t, err, "resume workspace")
	_, err = ws.PutObject(t.Context(), ws.Bucket(), "NUL.txt", []byte("escaped"), stow.PutOptions{})
	bloodMust(t, err, "write escaped object")
	bloodMust(t, ws.Close(), "close workspace")

	args := []string{"workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable", "--request-key", "capture", "--timeout", "5s"}
	output := bloodRunWorkspaceOK(t, args...)
	var response struct {
		Result struct {
			Checkpoint struct {
				ID string `json:"id"`
			} `json:"checkpoint"`
		} `json:"result"`
	}
	bloodDecodeJSONLine(t, output, &response)
	id := response.Result.Checkpoint.ID
	manifest, err := stow.LoadCheckpoint(registry, id)
	bloodMust(t, err, "load captured checkpoint")
	bloodCheck(t, len(manifest.Payloads) == 1, "expected one portable payload: %v", manifest.Payloads)
	payload := filepath.Join(registry, "checkpoints", id, "objects", manifest.Payloads[0].Path)
	resolve := append(args, "--resolve")
	bloodRunWorkspaceOK(t, resolve...)
	bloodMust(t, os.WriteFile(payload, []byte("changed"), 0o600), "same-size payload edit")
	bloodRunWorkspaceFailContains(t, "corrupt_checkpoint", resolve...)
	source := filepath.Join(t.TempDir(), "outside")
	bloodMust(t, os.WriteFile(source, []byte("escaped"), 0o600), "matching bytes outside checkpoint")
	bloodMust(t, os.Remove(payload), "remove corrupted payload")
	bloodMust(t, os.Symlink(source, payload), "link matching payload")
	bloodRunWorkspaceFailContains(t, "corrupt_checkpoint", resolve...)
	dest := filepath.Join(t.TempDir(), "restore")
	bloodRunWorkspaceFail(t, "workspace", "restore", "--checkpoint-id", id, "--registry-dir", registry, "--root", dest)
	_, err = os.Stat(dest)
	bloodCheck(t, os.IsNotExist(err), "restore created destination despite a linked payload: %v", err)
	bloodRunWorkspaceFail(t, "workspace", "export", "--checkpoint-id", id, "--registry-dir", registry, "--output", dest+".tgz")
}

func bloodReplaceWithLink(t *testing.T, path string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "outside")
	bloodMust(t, os.Rename(path, other), "move original outside checkpoint")
	bloodMust(t, os.Symlink(other, path), "link to unchanged bytes")
}

func TestBloodWorkspaceCheckpointDeltaIntegrity(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	registry := fixture.registry
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, "gone"), []byte("old"), 0o600), "create deleted file")
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, "same"), []byte("keep"), 0o600), "create retained file")
	base := bloodCheckpointID(t, registry, fixture.workspace)
	bloodMust(t, os.Remove(filepath.Join(fixture.root, "gone")), "remove deleted file")
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, "added"), []byte("new"), 0o600), "add file")
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, "seed.txt"), []byte("edit"), 0o600), "update seed")
	target := bloodCheckpointID(t, registry, fixture.workspace)
	common := []string{"--registry-dir", registry, "--from", base, "--to", target}
	delta := filepath.Join(t.TempDir(), "delta.json")
	create := append(append([]string{"workspace", "delta"}, common...), "--output", delta)
	bloodRunWorkspaceOK(t, create...)
	raw, err := os.ReadFile(delta)
	bloodMust(t, err, "read delta")
	doc, err := stow.DecodeDelta(raw)
	bloodMust(t, err, "decode Blood delta with Go")
	bloodCheck(t, doc.Files == 3 && doc.Bytes == 7, "delta totals: %+v", doc)
	var diff struct {
		Changes []stow.CheckpointChange `json:"changes"`
	}
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, append([]string{"workspace", "diff"}, common...)...), &diff)
	want, err := stow.CompareCheckpoints(registry, base, target)
	bloodMust(t, err, "compare checkpoints")
	bloodCheck(t, reflect.DeepEqual(diff.Changes, want), "diff=%v want=%v", diff.Changes, want)
	apply := []string{"workspace", "apply", "--registry-dir", registry, "--base", base, "--delta", delta}
	var result struct {
		ID string `json:"checkpoint_id"`
	}
	bloodDecodeJSONLine(t, bloodRunWorkspaceOK(t, apply...), &result)
	bloodCheckCheckpointModes(t, registry, result.ID)
	remaining, err := stow.CompareCheckpoints(registry, result.ID, target)
	bloodMust(t, err, "compare applied checkpoint")
	bloodCheck(t, len(remaining) == 0, "delta missed changes: %v", remaining)

	bloodReplaceWithLink(t, filepath.Join(registry, "checkpoints", target, "files", "seed.txt"))
	bloodMust(t, os.Remove(delta), "remove previous output")
	bloodRunWorkspaceFail(t, create...)
	bloodMust(t, os.WriteFile(delta, raw, 0o600), "restore valid delta")
	bloodReplaceWithLink(t, filepath.Join(registry, "checkpoints", base, "files", "same"))
	before, err := os.ReadDir(filepath.Join(registry, "checkpoints"))
	bloodMust(t, err, "enumerate checkpoints")
	bloodRunWorkspaceFail(t, apply...)
	after, err := os.ReadDir(filepath.Join(registry, "checkpoints"))
	bloodMust(t, err, "enumerate after apply")
	bloodCheck(t, len(before) == len(after), "failed apply retained a partial checkpoint")
}

func TestBloodWorkspaceRestoreRequiresFreshDestination(t *testing.T) {
	registry, wid := prepareBloodWorkspaceFiles(t, map[string]string{"note.txt": "original"})
	id := bloodCheckpointID(t, registry, wid)
	live, err := stow.ResumeWith(stow.WorkspaceOptions{RegistryDir: registry}, wid)
	bloodMust(t, err, "open source workspace")
	defer live.Close()
	note := filepath.Join(live.Dir(), "note.txt")
	bloodMust(t, os.WriteFile(note, []byte("newer"), 0o600), "edit source after capture")
	args := []string{"workspace", "restore", "--checkpoint-id", id, "--registry-dir", registry}
	for _, flags := range [][]string{
		{"--id", wid}, {"--workspace-id", wid}, {"--root", live.Dir()},
		{"--root", filepath.Join(t.TempDir(), "missing-parent", "restore")},
	} {
		if out, err := runBloodWorkspaceCLI(t, append(args, flags...)...); err == nil {
			t.Errorf("restored over a workspace or created a missing parent with %v: %s", flags, out)
		}
	}
	data, err := os.ReadFile(note)
	bloodMust(t, err, "read source after refused restore")
	bloodCheck(t, string(data) == "newer", "restore overwrote a live workspace: %q", data)
	dest := filepath.Join(t.TempDir(), "restored")
	lock, err := workspace.AcquireCapture(registry, wid)
	bloodMust(t, err, "acquire capture lock")
	_, restoreErr := runBloodWorkspaceCLI(t, append(args, "--root", dest)...)
	bloodMust(t, lock.Release(), "release capture lock")
	bloodCheck(t, restoreErr != nil, "restore ignored a concurrent Go capture")
	bloodRunWorkspaceOK(t, append(args, "--root", dest)...)
	data, err = os.ReadFile(filepath.Join(dest, "note.txt"))
	bloodMust(t, err, "read restored note")
	bloodCheck(t, string(data) == "original", "wrong restored contents: %q", data)
}
