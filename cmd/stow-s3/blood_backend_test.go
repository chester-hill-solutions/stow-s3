//go:build cgo && (darwin || linux)

package main

import (
	"context"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/runtime"
)

func TestParseBackendBlood(t *testing.T) {
	got, err := parseBackend("blood")
	if err != nil {
		t.Fatalf("parseBackend(blood): %v", err)
	}
	if got != runtime.BackendBlood {
		t.Fatalf("parseBackend(blood) = %q, want %q", got, runtime.BackendBlood)
	}
	if got, err := parseBackend(" Blood "); err != nil || got != runtime.BackendBlood {
		t.Fatalf("parseBackend( Blood ) = %q, %v", got, err)
	}
}

func TestOpenLocalStoreBloodPersists(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := openLocalStore(runtime.BackendBlood, dir)
	if err := store.CreateBucket(ctx, "cli-blood"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened := openLocalStore(runtime.BackendBlood, dir)
	defer reopened.Close()
	if _, err := reopened.HeadBucket(ctx, "cli-blood"); err != nil {
		t.Fatalf("head bucket after reopen: %v", err)
	}
}
