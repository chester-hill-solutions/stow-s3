package bloodapp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type bloodWorkspaceServeFixture struct {
	root      string
	registry  string
	workspace string
	bucket    string
}

func prepareBloodWorkspaceServe(t *testing.T, binary string) bloodWorkspaceServeFixture {
	t.Helper()
	base := t.TempDir()
	input := filepath.Join(base, "input.txt")
	if err := os.WriteFile(input, []byte("seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	registry := filepath.Join(base, "registry")
	manifest := filepath.Join(base, "task.json")
	document := map[string]any{
		"version": 1, "root": root, "registry_dir": registry, "bucket": "workspace",
		"inputs": []map[string]any{{"source": input, "destination": "seed.txt"}},
	}
	encoded, _ := json.Marshal(document)
	if err := os.WriteFile(manifest, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	prepared, err := exec.Command(binary, "workspace", "prepare", "--manifest", manifest).CombinedOutput()
	if err != nil {
		t.Fatalf("prepare: %v\n%s", err, prepared)
	}
	var prep struct {
		WorkspaceID string `json:"workspace_id"`
		Bucket      string `json:"bucket"`
	}
	if err := json.Unmarshal(prepared, &prep); err != nil {
		t.Fatalf("prepare json: %v", err)
	}
	return bloodWorkspaceServeFixture{root: root, registry: registry, workspace: prep.WorkspaceID, bucket: prep.Bucket}
}

func startBloodWorkspaceServe(t *testing.T, binary string, fixture bloodWorkspaceServeFixture) (map[string]any, *exec.Cmd) {
	t.Helper()
	cmd := exec.Command(binary, "workspace", "serve", "--id", fixture.workspace, "--registry-dir", fixture.registry)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	readyCh := make(chan map[string]any, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		line, err := reader.ReadString('\n')
		if err != nil {
			close(readyCh)
			return
		}
		var ready map[string]any
		if json.Unmarshal([]byte(line), &ready) == nil {
			readyCh <- ready
		}
	}()
	select {
	case ready := <-readyCh:
		if ready == nil {
			t.Fatal("serve exited before readiness")
		}
		return ready, cmd
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not report readiness")
		return nil, nil
	}
}

func verifyBloodWorkspaceServeS3(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("data/hello.txt"), Body: strings.NewReader("hello"), ContentType: aws.String("text/plain")}); err != nil {
		t.Fatalf("put: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(fixture.root, "data", "hello.txt")); err != nil || string(body) != "hello" {
		t.Fatalf("disk body=%q err=%v", body, err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("data/hello.txt")})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(body) != "hello" {
		t.Fatalf("get body=%q", body)
	}
	listed, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(fixture.bucket)})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, item := range listed.Contents {
		if aws.ToString(item.Key) == "data/hello.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list missing key: %+v", listed.Contents)
	}
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("data/hello.txt")}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "data", "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("disk file still exists: %v", err)
	}
	if _, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("data/hello.txt")}); err == nil {
		t.Fatal("get after delete succeeded")
	}
}

func TestBloodWorkspaceServeS3(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	endpoint, _ := ready["endpoint"].(string)
	access, _ := ready["access_key_id"].(string)
	secret, _ := ready["secret_access_key"].(string)
	if endpoint == "" || access == "" || secret == "" {
		t.Fatalf("incomplete readiness: %+v", ready)
	}
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider(access, secret, "")}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	verifyBloodWorkspaceServeS3(t, ctx, client, fixture)
}

func rewriteBloodWorkspaceRecord(t *testing.T, registry, id string, mutate func(map[string]any)) string {
	t.Helper()
	path := filepath.Join(registry, id+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	mutate(record)
	updated, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBloodWorkspaceResumeHonorsPersistedPolicyAndAuthority(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["policy_version"] = 0
	})
	output, err := runBloodWorkspaceCLI(t, "workspace", "resume", "--id", fixture.workspace, "--registry-dir", fixture.registry)
	if err == nil || !strings.Contains(output, "no supported persisted access policy") {
		t.Fatalf("unsupported persisted policy: err=%v output=%s", err, output)
	}
	path := rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["policy_version"] = 1
		record["authority_mask"] = 73
	})
	output, err = runBloodWorkspaceCLI(t, "workspace", "resume", "--id", fixture.workspace, "--registry-dir", fixture.registry)
	if err != nil {
		t.Fatalf("resume read-only policy: %v\n%s", err, output)
	}
	var view struct {
		Authority []string `json:"authority"`
	}
	if err := json.Unmarshal(bloodJSONLine(t, output), &view); err != nil {
		t.Fatalf("resume output=%s err=%v", output, err)
	}
	if strings.Join(view.Authority, ",") != "bucket.list,object.list,object.read" {
		t.Fatalf("resumed authority=%v", view.Authority)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(updated, &stored); err != nil || stored["authority_mask"] != float64(73) || stored["policy_version"] != float64(1) {
		t.Fatalf("resume did not preserve policy record: %s err=%v", updated, err)
	}
}

func TestBloodWorkspaceServeEnforcesPersistedAuthorityMask(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["policy_version"] = 1
		record["authority_mask"] = 73
	})
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	endpoint, _ := ready["endpoint"].(string)
	access, _ := ready["access_key_id"].(string)
	secret, _ := ready["secret_access_key"].(string)
	authority, _ := ready["authority"].([]any)
	if len(authority) != 3 || authority[0] != "bucket.list" || authority[1] != "object.list" || authority[2] != "object.read" {
		t.Fatalf("serve authority=%v", authority)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider(access, secret, "")}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("blocked.txt"), Body: strings.NewReader("no")}); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("read-only serve put err=%v", err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("seed.txt")})
	if err != nil {
		t.Fatalf("read-only serve get: %v", err)
	}
	data, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(data) != "seed" {
		t.Fatalf("read-only serve body=%q", data)
	}
	if _, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(fixture.bucket)}); err != nil {
		t.Fatalf("read-only serve list: %v", err)
	}
}
