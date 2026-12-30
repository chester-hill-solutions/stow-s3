package runthrough_test

import (
	"context"
	"errors"

	"github.com/chester-hill-solutions/stow-s3/internal/runthrough"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

type versionCostOutbox struct {
	runthrough.Outbox
	saves int
}

func (o *versionCostOutbox) SaveUpstreamState(bucket, key string, state runthrough.UpstreamState) error {
	o.saves++
	return o.Outbox.(interface {
		SaveUpstreamState(string, string, runthrough.UpstreamState) error
	}).SaveUpstreamState(bucket, key, state)
}
func (o *versionCostOutbox) UpstreamState(bucket, key string) (runthrough.UpstreamState, bool, error) {
	return o.Outbox.(interface {
		UpstreamState(string, string) (runthrough.UpstreamState, bool, error)
	}).UpstreamState(bucket, key)
}

// Change upstream once per eviction in both benchmark variants. A per-GET
// mutation would give a one-GET implementation less fixture work as well.
type versionCostCache struct {
	*storage.MemoryStore
	change func() error
}

func (s *versionCostCache) DeleteObject(ctx context.Context, bucket, key string) error {
	err := s.MemoryStore.DeleteObject(ctx, bucket, key)
	if err != nil && !errors.Is(err, storage.ErrObjectNotFound) {
		return err
	}
	if s.change != nil {
		if changeErr := s.change(); changeErr != nil {
			return changeErr
		}
	}
	return err
}
