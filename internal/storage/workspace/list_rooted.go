package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chester-hill-solutions/stow-s3/internal/rooted"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func (s *Store) ListObjectsV2(ctx context.Context, bucket string, opts storage.ListOptions) (*storage.ListResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	if err := s.checkFileSaveMarkerLocked(); err != nil {
		return nil, err
	}
	return s.listPageLocked(ctx, bucket, opts)
}

func (s *Store) listPageLocked(ctx context.Context, bucket string, opts storage.ListOptions) (*storage.ListResult, error) {
	all, err := s.listAll(ctx, bucket)
	if err != nil {
		return nil, err
	}
	filtered := make([]storage.ObjectMeta, 0, len(all))
	for key, info := range all {
		if strings.HasPrefix(key, opts.Prefix) {
			entry, _ := s.objectIndex.entry(bucket, key)
			filtered = append(filtered, *s.metaFromEntry(bucket, key, entry, info))
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Key < filtered[j].Key })
	return storage.PaginateObjects(filtered, opts), nil
}

type objectListing struct {
	ctx    context.Context
	start  string
	source *rooted.Root
	byKey  map[string]fs.FileInfo
}

// One locked inventory serves listing, quota reconciliation and empty-bucket
// checks. The index identifies escaped names; only live files supply sizes.
func (s *Store) listAll(ctx context.Context, bucket string) (map[string]fs.FileInfo, error) {
	if err := s.checkOpen(); err != nil {
		return nil, err
	}
	if !s.bucketExists(bucket) {
		return nil, storage.ErrBucketNotFound
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := s.readRoot()
	if err != nil {
		return nil, err
	}
	defer source.Close()
	start, err := filepath.Rel(s.root, s.bucketDir(bucket))
	if err != nil {
		return nil, err
	}
	list := objectListing{ctx: ctx, start: start, source: source, byKey: make(map[string]fs.FileInfo)}
	if err := fs.WalkDir(source.FS(), filepath.ToSlash(start), list.visit); err != nil {
		return nil, fmt.Errorf("workspace store: list %s: %w", bucket, err)
	}
	for key, entry := range s.objectIndex.Buckets[bucket] {
		if entry.Form != FormEscaped {
			continue
		}
		if err := list.add(key, EscapedPath(".", bucket, key)); err != nil {
			return nil, err
		}
	}
	if err := source.Check(); err != nil {
		return nil, err
	}
	return list.byKey, nil
}

func (l *objectListing) visit(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		if absence(err) {
			return nil
		}
		return uncertain(err)
	}
	if err := l.ctx.Err(); err != nil {
		return err
	}
	relative, err := filepath.Rel(l.start, path)
	if err != nil {
		return err
	}
	key, ok := KeyFromNaturalPath(relative)
	if !ok && entry.IsDir() {
		return fs.SkipDir
	}
	if !ok || !entry.Type().IsRegular() {
		return nil
	}
	return l.add(key, filepath.FromSlash(path))
}

func (l *objectListing) add(key, path string) error {
	if err := l.ctx.Err(); err != nil {
		return err
	}
	file, err := l.source.OpenRegularFile(path)
	if err != nil {
		if errors.Is(err, rooted.ErrUnsupported) {
			return err
		}
		if absence(err) {
			return nil
		}
		return uncertain(err)
	}
	info, err := file.Stat()
	file.Close()
	if err != nil {
		return uncertain(err)
	}
	l.byKey[key] = info
	return nil
}
