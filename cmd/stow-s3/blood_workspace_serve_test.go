package main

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

func TestBloodWorkspaceServeS3(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.Command(binary, "workspace", "serve", "--id", prep.WorkspaceID, "--registry-dir", registry)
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
	var ready map[string]any
	select {
	case ready = <-readyCh:
		if ready == nil {
			t.Fatal("serve exited before readiness")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not report readiness")
	}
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
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(prep.Bucket), Key: aws.String("data/hello.txt"), Body: strings.NewReader("hello"), ContentType: aws.String("text/plain")}); err != nil {
		t.Fatalf("put: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(root, "data", "hello.txt")); err != nil || string(body) != "hello" {
		t.Fatalf("disk body=%q err=%v", body, err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(prep.Bucket), Key: aws.String("data/hello.txt")})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(body) != "hello" {
		t.Fatalf("get body=%q", body)
	}
	listed, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(prep.Bucket)})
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
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(prep.Bucket), Key: aws.String("data/hello.txt")}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "data", "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("disk file still exists: %v", err)
	}
	if _, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(prep.Bucket), Key: aws.String("data/hello.txt")}); err == nil {
		t.Fatal("get after delete succeeded")
	}
}
