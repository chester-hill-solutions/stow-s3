// Command bloodperf compares the standalone Blood S3 application against the
// Go server (built with CGO_ENABLED=0, so it uses the legacy Go store) over
// real signed HTTP requests made with the AWS SDK v2.
package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type server struct {
	name     string
	cmd      *exec.Cmd
	tempDir  string
	endpoint string
	access   string
	secret   string
}

func startServer(name, binary string, args []string) (*server, error) {
	tempDir, err := os.MkdirTemp("", "stow-perf-"+name+"-")
	if err != nil {
		return nil, err
	}
	fullArgs := append(args, "--data-dir", tempDir)
	cmd := exec.Command(binary, fullArgs...)
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "STOW_READY ") {
				select {
				case ready <- line:
				default:
				}
			}
		}
	}()
	var line string
	select {
	case got := <-ready:
		line = got
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("%s: timed out waiting for STOW_READY", name)
	}
	s := &server{name: name, cmd: cmd, tempDir: tempDir}
	for _, field := range strings.Fields(line) {
		switch {
		case strings.HasPrefix(field, "endpoint="):
			s.endpoint = strings.TrimPrefix(field, "endpoint=")
		case strings.HasPrefix(field, "access_key="):
			s.access = strings.TrimPrefix(field, "access_key=")
		case strings.HasPrefix(field, "secret_key="):
			s.secret = strings.TrimPrefix(field, "secret_key=")
		}
	}
	if s.endpoint == "" || s.access == "" || s.secret == "" {
		s.stop()
		return nil, fmt.Errorf("%s: incomplete STOW_READY line %q", name, line)
	}
	return s, nil
}

func (s *server) stop() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_, _ = s.cmd.Process.Wait()
	}
	_ = os.RemoveAll(s.tempDir)
}

type result struct {
	op       string
	duration time.Duration
	count    int
}

func measure(name string, ops int, fn func() error) result {
	start := time.Now()
	for i := 0; i < ops; i++ {
		if err := fn(); err != nil {
			panic(fmt.Sprintf("%s failed at op %d: %v", name, i, err))
		}
	}
	return result{op: name, duration: time.Since(start), count: ops}
}

func benchmarkServer(s *server, ops int) ([]result, error) {
	cfg := aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider(s.access, s.secret, ""),
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(s.endpoint)
		o.UsePathStyle = true
	})
	ctx := context.Background()
	bucket := "bench-bucket"
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		return nil, fmt.Errorf("%s create bucket: %w", s.name, err)
	}
	body := bytes.Repeat([]byte("a"), 1024)
	for i := 0; i < 20; i++ {
		if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("warmup"), Body: bytes.NewReader(body)}); err != nil {
			return nil, fmt.Errorf("%s warmup: %w", s.name, err)
		}
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("object"), Body: bytes.NewReader(body)}); err != nil {
		return nil, fmt.Errorf("%s seed put: %w", s.name, err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String("object")})
	if err != nil {
		return nil, fmt.Errorf("%s seed get: %w", s.name, err)
	}
	gotBytes, err := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if err != nil || !bytes.Equal(gotBytes, body) {
		return nil, fmt.Errorf("%s seed get returned %d bytes, err=%v", s.name, len(gotBytes), err)
	}
	list, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket)})
	if err != nil || len(list.Contents) != 2 {
		return nil, fmt.Errorf("%s seed list = %d err=%v", s.name, len(list.Contents), err)
	}

	out := make([]result, 0, 4)
	out = append(out, measure("PutObject 1KiB", ops, func() error {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("object"), Body: bytes.NewReader(body)})
		return err
	}))
	out = append(out, measure("GetObject 1KiB", ops, func() error {
		resp, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String("object")})
		if err != nil {
			return err
		}
		data, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if len(data) != len(body) {
			return fmt.Errorf("get returned %d bytes, want %d", len(data), len(body))
		}
		return nil
	}))
	out = append(out, measure("HeadObject", ops, func() error {
		_, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String("object")})
		return err
	}))
	out = append(out, measure("ListObjectsV2", ops, func() error {
		_, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket)})
		return err
	}))
	return out, nil
}

func main() {
	bloodBinary := flag.String("blood", "bin/stow-blood", "standalone Blood S3 application")
	goBinary := flag.String("go-binary", "bin/stow-s3-go", "Go server built with CGO_ENABLED=0 (legacy Go store)")
	ops := flag.Int("ops", 500, "requests per operation")
	backend := flag.String("backend", "memory", "storage backend name passed to each server")
	flag.Parse()
	if *ops <= 0 {
		fmt.Fprintln(os.Stderr, "ops must be positive")
		os.Exit(2)
	}

	specs := []struct {
		name   string
		binary string
		args   []string
	}{
		{"blood-app", *bloodBinary, []string{"serve", "--port", "0", "--backend", *backend}},
		{"go-server", *goBinary, []string{"serve", "--port", "0", "--backend", *backend}},
	}

	results := make(map[string][]result)
	for _, spec := range specs {
		srv, err := startServer(spec.name, spec.binary, spec.args)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "%s ready at %s\n", spec.name, srv.endpoint)
		measured, err := benchmarkServer(srv, *ops)
		srv.stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		results[spec.name] = measured
	}

	fmt.Printf("ops=%d backend=%s\n", *ops, *backend)
	fmt.Printf("%-18s %-20s %12s %12s\n", "server", "operation", "us/op", "ops/s")
	for _, spec := range specs {
		for _, r := range results[spec.name] {
			us := float64(r.duration.Microseconds()) / float64(r.count)
			perSecond := float64(r.count) / r.duration.Seconds()
			fmt.Printf("%-18s %-20s %12.1f %12.0f\n", spec.name, r.op, us, perSecond)
		}
	}
}
