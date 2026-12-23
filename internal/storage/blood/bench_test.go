//go:build cgo && (darwin || linux)

package blood_test

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
)

type benchFactory struct {
	name string
	open func(*testing.B) storage.Store
}

func benchFactories() []benchFactory {
	return []benchFactory{
		{
			name: "go-memory",
			open: func(*testing.B) storage.Store { return storage.NewMemoryStore() },
		},
		{
			name: "go-filesystem",
			open: func(b *testing.B) storage.Store {
				store, err := fs.NewFilesystemStore(b.TempDir())
				if err != nil {
					b.Fatalf("open go filesystem: %v", err)
				}
				return store
			},
		},
		{
			name: "blood-memory",
			open: func(b *testing.B) storage.Store {
				store, err := blood.NewMemoryStore()
				if err != nil {
					b.Fatalf("open blood memory: %v", err)
				}
				return store
			},
		},
		{
			name: "blood-filesystem",
			open: func(b *testing.B) storage.Store {
				store, err := blood.NewFilesystemStore(b.TempDir())
				if err != nil {
					b.Fatalf("open blood filesystem: %v", err)
				}
				return store
			},
		},
	}
}

func benchSize(size int) []byte {
	body := make([]byte, size)
	for i := range body {
		body[i] = byte('a' + i%26)
	}
	return body
}

func BenchmarkStorePut1KiB(b *testing.B) {
	body := benchSize(1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := store.PutObject(ctx, "bench", "object", bytes.NewReader(body), storage.PutOptions{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStoreGet1KiB(b *testing.B) {
	body := benchSize(1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			if _, err := store.PutObject(ctx, "bench", "object", bytes.NewReader(body), storage.PutOptions{}); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				rc, _, err := store.GetObject(ctx, "bench", "object")
				if err != nil {
					b.Fatal(err)
				}
				if _, err := io.ReadAll(rc); err != nil {
					b.Fatal(err)
				}
				if err := rc.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStoreHead1KiB(b *testing.B) {
	body := benchSize(1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			if _, err := store.PutObject(ctx, "bench", "object", bytes.NewReader(body), storage.PutOptions{}); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := store.HeadObject(ctx, "bench", "object"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStoreList200(b *testing.B) {
	body := []byte("value")
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			for i := 0; i < 200; i++ {
				key := "dir/" + string(rune('a'+i%26)) + "/" + string(rune('0'+i%10)) + "/" + "key"
				if _, err := store.PutObject(ctx, "bench", key, bytes.NewReader(body), storage.PutOptions{}); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := store.ListObjectsV2(ctx, "bench", storage.ListOptions{MaxKeys: 1000}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStorePut1MiB(b *testing.B) {
	body := benchSize(1024 * 1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := store.PutObject(ctx, "bench", "object", bytes.NewReader(body), storage.PutOptions{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStorePut1KiBParallel(b *testing.B) {
	body := benchSize(1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, err := store.PutObject(ctx, "bench", "object", bytes.NewReader(body), storage.PutOptions{}); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

func BenchmarkStorePut1KiBWith200Objects(b *testing.B) {
	body := benchSize(1024)
	for _, f := range benchFactories() {
		b.Run(f.name, func(b *testing.B) {
			store := f.open(b)
			defer store.Close()
			ctx := context.Background()
			if err := store.CreateBucket(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
			for i := 0; i < 200; i++ {
				key := "seed/" + string(rune('a'+i%26)) + "/" + string(rune('0'+i%10))
				if _, err := store.PutObject(ctx, "bench", key, bytes.NewReader(body), storage.PutOptions{}); err != nil {
					b.Fatal(err)
				}
			}
			if _, err := store.PutObject(ctx, "bench", "hot", bytes.NewReader(body), storage.PutOptions{}); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := store.PutObject(ctx, "bench", "hot", bytes.NewReader(body), storage.PutOptions{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
