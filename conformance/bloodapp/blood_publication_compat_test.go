package bloodapp

import (
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestBloodOlderReaderPublicationBarrier(t *testing.T) {
	b := releaseBinaries(t)
	readers := map[string]string{"rc4": b.rc4}
	if rc5 := os.Getenv("STOW_BLOOD_RC5_APP"); rc5 != "" {
		readers["rc5"] = rc5
	}
	for version, reader := range readers {
		t.Run(version, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "live")
			client, cmd := openBloodBodies(t, dir)
			bloodClientCreateBucket(t, t.Context(), client, "bucket")
			bloodClientPut(t, t.Context(), client, "key", "original")
			bloodClientPut(t, t.Context(), client, "other", "preserved")
			restore := denyBloodBodyWrites(t, dir)
			bloodCheck(t, deleteBloodBody(t, client, "key") != nil, "acknowledged a blocked retirement")
			bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			restore()

			stopped := migrationCopy(t, dir, "blocked")
			before := migrationSnapshot(t, stopped)
			bloodCheck(t, before["parts/.stow-publication"] != "", "missing journal")
			bloodRefuseServe(t, reader, "multipart", "serve", "--port=0", "--data-dir", stopped)
			bloodCheck(t, maps.Equal(before, migrationSnapshot(t, stopped)), "old reader modified pending work")

			current, server := openBloodBodies(t, dir)
			bloodCheck(t, bloodClientBody(t, t.Context(), current, "bucket", "other") == "preserved", "recovery failed")
			bloodSignalShutdown(t, server, syscall.SIGTERM)
			checkOlderWriter(t, reader, dir)
		})
	}
}

// An older snapshot writer drops ownership fields even for untouched keys.
// Preserve their readable contents and refuse to retire those files.
func checkOlderWriter(t *testing.T, reader, dir string) {
	t.Helper()
	fields, cmd := migrationServer(t, reader, dir)
	_, data := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/other"}, 200)
	bloodCheck(t, data == "preserved", "old reader lost untouched value")
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket/older", body: "old writer"}, 200)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	for range 2 {
		current, server := openBloodBodies(t, dir)
		for key, want := range map[string]string{"other": "preserved", "older": "old writer"} {
			bloodCheck(t, bloodClientBody(t, t.Context(), current, "bucket", key) == want, "lost %s", key)
			bloodCheck(t, deleteBloodBody(t, current, key) != nil, "adopted unverified %s after downgrade", key)
		}
		bloodSignalShutdown(t, server, syscall.SIGTERM)
	}
}
