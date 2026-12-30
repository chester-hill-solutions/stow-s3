package runthrough

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Fixtures are seeded by a separate process so encoder memory does not enter
// the benchmark process high-water RSS. Run this diagnostic on Linux.
func outboxReadCostFixtures() []struct {
	name   string
	depth  int
	queued bool
} {
	return []struct {
		name   string
		depth  int
		queued bool
	}{
		{"provenance=0", 0, false}, {"provenance=2048", 2048, false},
		{"provenance=16384", 16384, false}, {"provenance=65536", 65536, false},
		{"provenance=262144", 262144, false}, {"mixed=1024", 1024, true}, {"mixed=16384", 16384, true},
	}
}

func TestOutboxReadCostSeed(t *testing.T) {
	root := os.Getenv("STOW_OUTBOX_READ_COST_SEED")
	if root == "" {
		t.Skip("separate-process diagnostic fixture generator")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{}
	for _, fixture := range outboxReadCostFixtures() {
		path := filepath.Join(root, fixture.name)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("fixture must be new: %s: %v", path, err)
		}
		outbox, err := NewFileOutbox(path)
		if err != nil {
			t.Fatal(err)
		}
		err = outbox.withState(func(s *outboxState) error {
			for i := 0; i < fixture.depth; i++ {
				s.provenance[outboxIdentity("bucket", fmt.Sprintf("seed-%06d", i))] = UpstreamState{ETag: "0123456789abcdef0123456789abcdef"}
				if fixture.queued {
					s.enqueue(OutboxEntry{Operation: OutboxPut, Bucket: "bucket", Key: fmt.Sprintf("pending-%06d", i), Version: "committed-version", UpstreamAbsent: true, CreatedAt: time.Unix(1700000000, 0).UTC()})
				}
			}
			s.provenance[outboxIdentity("bucket", "target")] = UpstreamState{ETag: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		manifest[fixture.name] = map[string]any{"provenanceRows": fixture.depth + 1, "pendingRows": len(outbox.state.entries), "bytes": info.Size()}
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
