package runtime

import (
	"context"
	"math"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

// RefreshUsage reconciles managed persistent records while excluding runtime mutations.
func (i *Instance) RefreshUsage(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.checkOpen(); err != nil {
		return err
	}
	i.usageDirty = true
	if err := i.rescanUsageLocked(ctx, true); err != nil {
		return err
	}
	return i.recoveryErr
}

func (i *Instance) refreshUsageObservationLocked(ctx context.Context) error {
	if !i.usageDirty && i.options.Backend != BackendWorkspace && !(i.options.Backend == BackendFilesystem && i.saveRequestsLocked()) {
		return nil
	}
	if i.options.Backend == BackendFilesystem {
		if _, ok := i.store.(storage.UsageRevisionStore); ok {
			observation, err := observeStoredUsage(ctx, i.store)
			if err != nil {
				return err
			}
			if observation.revision == i.usageRevision && !i.usageDirty {
				i.recoveryErr = observation.blocked
				i.usageDirty = observation.blocked != nil
				return nil
			}
		}
	}
	return i.rescanUsageLocked(ctx, false)
}

func (i *Instance) rescanUsageLocked(ctx context.Context, confirmMissing bool) error {
	options := i.options
	options.MaxBytes, options.MaxObjects, options.MaxMultipartUploads = math.MaxInt64, math.MaxInt64, math.MaxInt64
	snapshot, err := i.snapshotUsage(ctx, options)
	if err != nil {
		return err
	}
	if i.options.Backend == BackendMemory {
		if err := i.preserveUnconfirmedReservations(ctx, &snapshot, confirmMissing); err != nil {
			return err
		}
	}
	i.usageState.adopt(snapshot)
	return nil
}

func (i *Instance) preserveUnconfirmedReservations(ctx context.Context, snapshot *usageState, confirmMissing bool) error {
	for id, held := range i.multipart {
		if _, found := snapshot.multipart[id]; found {
			continue
		}
		// Only explicit refresh can resolve a lost abort acknowledgement.
		if confirmMissing {
			_, err := i.multipartStore.GetMultipartUpload(ctx, id)
			if confirmedUploadMissing(err) {
				continue
			}
			if err != nil {
				return err
			}
		}
		upload := held.upload
		_, exists, err := i.objectSize(ctx, upload.Bucket, upload.Key)
		if err != nil {
			return err
		}
		size := held.bytes()
		if size > math.MaxInt64-snapshot.reservedBytes {
			return ErrQuotaExceeded
		}
		snapshot.multipart[id] = held
		snapshot.reservedBytes += size
		target := objectTarget(upload.Bucket, upload.Key)
		snapshot.addMultipartTarget(target)
		snapshot.reconcileTargetReservation(target, exists)
	}
	return nil
}

func (i *Instance) refreshPersistentUsageLocked(ctx context.Context) error {
	if err := i.refreshUsageObservationLocked(ctx); err != nil {
		return err
	}
	return i.recoveryErr
}

func (i *Instance) checkMutationLocked(ctx context.Context) error {
	if err := i.checkOpen(); err != nil {
		return err
	}
	return i.refreshPersistentUsageLocked(ctx)
}
