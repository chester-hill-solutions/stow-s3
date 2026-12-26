package bloodapp

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
)

func migrationCandidate(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	t.Setenv("HOME", t.TempDir())
	return binary
}

// Use the embedding API for offline fault injection. The positive release
// rehearsal independently builds its store through the previous executable.
func migrationSeed(t *testing.T) (string, string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source")
	s, err := fs.NewFilesystemStore(source)
	bloodMust(t, err, "create legacy fixture")
	defer s.Close()
	bloodMust(t, s.CreateBucket(t.Context(), "bucket"), "create legacy bucket")
	_, err = s.PutObject(t.Context(), "bucket", "key", strings.NewReader("data"), storage.PutOptions{ChecksumAlgorithm: "SHA256", ComputeChecksum: true})
	bloodMust(t, err, "put legacy bytes")
	u, err := s.CreateMultipartUpload(t.Context(), "bucket", "pending", storage.MultipartOptions{ContentType: "text/plain", ChecksumAlgorithm: "SHA256"})
	bloodMust(t, err, "create legacy upload")
	_, err = s.UploadPart(t.Context(), u.UploadID, 3, strings.NewReader("part"))
	bloodMust(t, err, "stage legacy part")
	return source, filepath.Join(".multipart", u.UploadID)
}

func editMigrationFile(t *testing.T, path string, edit func([]byte) []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	bloodMust(t, err, "read record")
	bloodMust(t, os.WriteFile(path, edit(data), 0o600), "edit record")
}

func checkMigrationRefusal(t *testing.T, binary, src, want string) {
	t.Helper()
	base := filepath.Dir(src)
	before := migrationSnapshot(t, base)
	migrateStore(t, binary, src, filepath.Join(base, filepath.Base(src)+"-destination"), want)
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, base)), "refused migration modified the source or left a partial destination")
}

func TestBloodMigrationRefusesAmbiguousState(t *testing.T) {
	binary := migrationCandidate(t)
	source, upload := migrationSeed(t)
	record := "buckets/bucket/objects/6b6579"
	for name, test := range map[string]struct{ path, body, want string }{
		"mixed":                {"state.json", "{}", "mixed"},
		"unmanaged":            {".stow-owner", `{"owner":"other","version":1}`, "ownership"},
		"identity":             {".save-identity.json", "bad", "identity"},
		"pending":              {".save-pending.json", "{}", "pending save"},
		"receipt":              {".save-requests/receipt.json", "{}", "receipts"},
		"capacity":             {".capacity-binding.json", "{}", "unexpected"},
		"recovery":             {".recovery-holds.json", "{}", "unexpected"},
		"temp":                 {".tmp-do-not-delete", "mine", "unexpected"},
		"bucket":               {"buckets/bucket/bucket.json", `{"created_at":"bad"}`, "bucket"},
		"sidecar":              {"buckets/bucket/objects/6b6579.stowmeta", "sidecar", "object"},
		"header":               {record, "STOWOBJ2\xff\xff\xff\xff", "object"},
		"ownerless-upload":     {filepath.Join(upload, "manifest.json"), `{"key":"pending","bucket":"lost","initiated":"2026-01-01T00:00:00Z"}`, "no bucket"},
		"part-number":          {filepath.Join(upload, "part-00000"), "x", "upload"},
		"ambiguous-part":       {filepath.Join(upload, "part-00003.tmp"), "x", "upload"},
		"unsupported-checksum": {filepath.Join(upload, "manifest.json"), `{"key":"pending","bucket":"bucket","initiated":"2026-01-01T00:00:00Z","checksum_algorithm":"other"}`, "upload"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := migrationCopy(t, source, name)
			bloodMust(t, os.WriteFile(filepath.Join(dir, test.path), []byte(test.body), 0o600), "inject "+name)
			checkMigrationRefusal(t, binary, dir, test.want)
		})
	}
	t.Run("changed-data", func(t *testing.T) {
		dir := migrationCopy(t, source, "changed")
		editMigrationFile(t, filepath.Join(dir, record), func(raw []byte) []byte { raw[len(raw)-1] ^= 1; return raw })
		checkMigrationRefusal(t, binary, dir, "object")
	})
	t.Run("checksum", func(t *testing.T) {
		dir := migrationCopy(t, source, "checksum")
		editMigrationFile(t, filepath.Join(dir, record), func(raw []byte) []byte {
			pos := bytes.Index(raw, []byte("Om6weQ"))
			bloodCheck(t, pos >= 0, "missing SHA256 fixture")
			raw[pos] = 'A'
			return raw
		})
		checkMigrationRefusal(t, binary, dir, "checksum")
	})
}

func TestBloodMigrationRejectsMixedMarkers(t *testing.T) {
	binary := migrationCandidate(t)
	source, _ := migrationSeed(t)
	clean := source + "-blood"
	migrateStore(t, binary, source, clean, "")
	for _, marker := range []string{"buckets", ".multipart", ".save-requests", ".save-identity.json",
		".capacity-binding.json", ".recovery-holds.json", ".recovery-holds.identity"} {
		t.Run(marker, func(t *testing.T) {
			dir := migrationCopy(t, clean, "mixed-"+marker)
			bloodMust(t, os.WriteFile(filepath.Join(dir, marker), []byte("unexpected"), 0o600), "inject conflicting marker")
			before := migrationSnapshot(t, dir)
			bloodRefuseServe(t, binary, "mixed", "serve", "--port", "0", "--data-dir", dir)
			bloodCheck(t, maps.Equal(before, migrationSnapshot(t, dir)), "startup modified the conflicting layout")
		})
	}
}

func TestBloodMigrationRefusesLinksAndLiveSources(t *testing.T) {
	binary := migrationCandidate(t)
	source, upload := migrationSeed(t)
	for i, name := range []string{"buckets/bucket/objects/6b6579", "buckets/bucket/objects", "buckets/bucket/bucket.json", filepath.Join(upload, "part-00003"), ".stow.lock", ".save-requests"} {
		t.Run(name, func(t *testing.T) {
			dir := migrationCopy(t, source, fmt.Sprintf("link-%d", i))
			path := filepath.Join(dir, name)
			bloodMust(t, os.RemoveAll(path), "remove copied file")
			target := filepath.Join(source, name)
			if name == "buckets/bucket/objects" {
				target = t.TempDir()
			}
			bloodMust(t, os.Symlink(target, path), "link to another store")
			checkMigrationRefusal(t, binary, dir, "stow-s3 migrate:")
		})
	}
	t.Run("hard-link", func(t *testing.T) {
		dir := migrationCopy(t, source, "hardlink")
		path := filepath.Join(dir, "buckets/bucket/objects/6b6579")
		bloodMust(t, os.Link(path, filepath.Join(filepath.Dir(dir), "external")), "make hard link")
		checkMigrationRefusal(t, binary, dir, "hard-linked")
	})
	t.Run("no-lock", func(t *testing.T) {
		dir := migrationCopy(t, source, "no-lock")
		bloodMust(t, os.Remove(filepath.Join(dir, ".stow.lock")), "remove lock")
		checkMigrationRefusal(t, binary, dir, "lock")
	})
	t.Run("locked", func(t *testing.T) {
		s, err := fs.NewFilesystemStore(source)
		bloodMust(t, err, "lock source")
		defer s.Close()
		checkMigrationRefusal(t, binary, source, "in use")
	})
	t.Run("destinations", func(t *testing.T) {
		link := filepath.Join(filepath.Dir(source), "dangling")
		bloodMust(t, os.Symlink("missing", link), "make dangling link")
		before := migrationSnapshot(t, filepath.Dir(source))
		for _, target := range []string{source, link, filepath.Join(source, "child"), filepath.Join(source, "buckets", "child")} {
			migrateStore(t, binary, source, target, "destination")
		}
		bloodCheck(t, maps.Equal(before, migrationSnapshot(t, filepath.Dir(source))), "unsafe destination was touched")
	})
}

// Wait only until at least one body has been staged, before the snapshot is
// written. A real kill leaves exactly the evidence an operator would see.
func interruptMigration(t *testing.T, binary, source, target, fault string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "migrate", "--from", source, "--to", target)
	cmd.Env = envWithout("STOW_")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	bloodMust(t, cmd.Start(), "start migration")
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("no staged body observed")
		case <-tick.C:
			matches, err := filepath.Glob(filepath.Join(filepath.Dir(source), ".stow-migrate-*", "bodies", "*"))
			bloodMust(t, err, "find staging directory")
			if len(matches) == 0 {
				_, err = os.Stat(target)
				bloodCheck(t, os.IsNotExist(err), "migration finished before fault injection")
				continue
			}
			var want string
			switch fault {
			case "kill":
				bloodMust(t, cmd.Process.Kill(), "interrupt copy")
			case "concurrent-destination":
				bloodMust(t, os.Mkdir(target, 0o700), "reserve destination during copy")
				want = "publish destination"
			case "changed-source":
				// A non-cooperating tool bypassed the advisory lock after
				// the owner had been read. Even a same-size edit must block publication.
				path := filepath.Join(source, ".stow-owner")
				editMigrationFile(t, path, func(raw []byte) []byte {
					return bytes.Replace(raw, []byte("stow"), []byte("else"), 1)
				})
				want = "source changed"
			}
			err = cmd.Wait()
			bloodCheck(t, err != nil && ctx.Err() == nil, "migration should not publish: %v %s", err, stderr.String())
			bloodCheck(t, strings.Contains(stderr.String(), want), "wrong publication error: %s", stderr.String())
			return filepath.Dir(filepath.Dir(matches[0]))
		}
	}
}

func TestBloodMigrationInterruptedPublication(t *testing.T) {
	binary := migrationCandidate(t)
	for _, fault := range []string{"kill", "concurrent-destination", "changed-source"} {
		t.Run(fault, func(t *testing.T) {
			source, _ := migrationSeed(t)
			parent := filepath.Dir(source)
			target := filepath.Join(parent, "destination")
			for i := range 256 {
				key := hex.EncodeToString([]byte(fmt.Sprintf("json/%d", i)))
				record := `{"version":1,"data":"YQ==","etag":"\"0cc175b9c0f1b6a831c399e269772661\"","last_modified":"2025-01-02T00:00:00Z","metadata":{"X-Amz-Meta-A":"b"}}`
				bloodMust(t, os.WriteFile(filepath.Join(source, "buckets/bucket/objects", key), []byte(record), 0o600), "write mixed v1 record")
			}
			before := migrationSnapshot(t, source)
			stage := interruptMigration(t, binary, source, target, fault)
			if fault != "kill" {
				_, err := os.Stat(stage)
				bloodCheck(t, os.IsNotExist(err), "refusal left staging data: %v", err)
			}
			switch fault {
			case "changed-source":
				_, err := os.Stat(target)
				bloodCheck(t, os.IsNotExist(err), "changed source published: %v", err)
				delete(before, ".stow-owner")
			case "concurrent-destination":
				entries, err := os.ReadDir(target)
				bloodMust(t, err, "read concurrent destination")
				bloodCheck(t, len(entries) == 0, "migration replaced concurrent directory")
			case "kill":
				_, err := os.Stat(target)
				bloodCheck(t, os.IsNotExist(err), "interrupted copy was published: %v", err)
				left := migrationSnapshot(t, stage)
				migrateStore(t, binary, source, target, "")
				bloodCheck(t, maps.Equal(left, migrationSnapshot(t, stage)), "retry reused abandoned staging data")
				fields, cmd := migrationServer(t, binary, target)
				got, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/json/17"}, 200)
				bloodCheck(t, body == "a" && got.Header.Get("X-Amz-Meta-A") == "b", "bad v1 record after retry")
				bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			}
			after := migrationSnapshot(t, source)
			if fault == "changed-source" {
				delete(after, ".stow-owner")
			}
			bloodCheck(t, maps.Equal(before, after), "interrupted migration changed the source")
		})
	}
}
