package bloodapp

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/conformance/internal/listingwalk"
)

func TestBloodMultipartMigratedListing(t *testing.T) {
	binary := migrationCandidate(t)
	source, upload := migrationSeed(t)
	target := source + "-new"
	migrateStore(t, binary, source, target, "")
	fields, cmd := migrationServer(t, binary, target)
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	page, err := client.ListMultipartUploads(t.Context(), &s3.ListMultipartUploadsInput{Bucket: aws.String("bucket")})
	bloodMust(t, err, "list imported upload")
	if len(page.Uploads) != 1 || aws.ToString(page.Uploads[0].UploadId) != filepath.Base(upload) {
		t.Fatal("migration did not preserve the listed upload ID")
	}
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
}

func TestBloodMultipartPagedReopen(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	t.Run("filesystem", func(t *testing.T) {
		dir := t.TempDir()
		args := []string{"serve", "--port", "0", "--data-dir", dir}
		fields, cmd := startTestBlood(t, nil, args...)
		client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
		bloodClientCreateBucket(t, t.Context(), client, "uploads")
		listingwalk.Check(t, client, "uploads", func() *s3.Client {
			bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			fields, _ := startTestBlood(t, nil, args...)
			return s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
		})
	})
	t.Run("workspace", func(t *testing.T) {
		fixture := prepareBloodWorkspaceServe(t, binary)
		ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
		_, client := bloodWorkspaceClientFromReady(t, ready)
		listingwalk.Check(t, client, fixture.bucket, func() *s3.Client {
			bloodSignalShutdown(t, cmd, syscall.SIGTERM)
			ready, _ := startBloodWorkspaceServe(t, binary, fixture)
			_, next := bloodWorkspaceClientFromReady(t, ready)
			return next
		})
	})
}
