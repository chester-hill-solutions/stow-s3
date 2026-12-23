package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/chester-hill-solutions/stow-s3/internal/authority"
	"github.com/chester-hill-solutions/stow-s3/internal/policy"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

var errObjectSizeExceeded = errors.New("object stream exceeds declared size")

func (i *Instance) OpenObject(ctx context.Context, bucket, key string) (io.ReadCloser, Object, error) {
	return i.openObject(ctx, bucket, key, nil)
}

func (i *Instance) OpenObjectRange(ctx context.Context, bucket, key string, span storage.ObjectRange) (io.ReadCloser, Object, error) {
	if span.Offset < 0 || span.Length < 0 {
		return nil, Object{}, fmt.Errorf("object range offset and length must not be negative")
	}
	return i.openObject(ctx, bucket, key, &span)
}

func (i *Instance) openObject(ctx context.Context, bucket, key string, span *storage.ObjectRange) (io.ReadCloser, Object, error) {
	if err := i.checkContext(ctx); err != nil {
		return nil, Object{}, err
	}
	if err := i.checkResource(authority.ObjectRead, policy.Object(bucket, key)); err != nil {
		return nil, Object{}, err
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	if err := i.checkOpen(); err != nil {
		return nil, Object{}, err
	}
	reader, meta, err := i.openStoreRange(ctx, bucket, key, span)
	if err != nil {
		if reader != nil {
			_ = reader.Close()
		}
		return nil, Object{}, err
	}
	size := meta.Size
	if span != nil {
		size = span.Length
	}
	stream := &objectStream{instance: i, context: ctx, bucket: bucket, key: key, reader: reader, size: size}
	if seeker, ok := reader.(io.Seeker); ok {
		return &seekableObjectStream{objectStream: stream, seeker: seeker}, objectFromMeta(meta, nil), nil
	}
	return stream, objectFromMeta(meta, nil), nil
}

func (i *Instance) openStoreRange(ctx context.Context, bucket, key string, span *storage.ObjectRange) (io.ReadCloser, *storage.ObjectMeta, error) {
	if ranged, ok := i.store.(storage.RangeStore); ok && span != nil {
		return ranged.OpenObjectRange(ctx, bucket, key, *span)
	}
	reader, meta, err := i.store.GetObject(ctx, bucket, key)
	if err != nil || span == nil {
		return reader, meta, err
	}
	if span.Offset > meta.Size || span.Length > meta.Size-span.Offset {
		_ = reader.Close()
		return nil, nil, fmt.Errorf("object range exceeds object size")
	}
	var skipErr error
	if seeker, ok := reader.(io.Seeker); ok {
		_, skipErr = seeker.Seek(span.Offset, io.SeekStart)
	} else {
		_, skipErr = io.CopyN(io.Discard, reader, span.Offset)
	}
	if skipErr != nil {
		_ = reader.Close()
		return nil, nil, skipErr
	}
	return &limitedObjectReader{Reader: io.LimitReader(reader, span.Length), closer: reader}, meta, nil
}

type limitedObjectReader struct {
	io.Reader
	closer io.Closer
}

func (r *limitedObjectReader) Close() error { return r.closer.Close() }

type objectStream struct {
	mu       sync.Mutex
	instance *Instance
	context  context.Context
	bucket   string
	key      string
	reader   io.ReadCloser
	closed   bool
	size     int64
	position int64
}

// TryTakeBytes adopts an underlying reader's already-owned byte slice when nothing
// has been read yet. It reports false for stores whose readers are streaming or
// borrowed, leaving Read as the only path for them.
func (r *objectStream) TryTakeBytes() ([]byte, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, false, io.ErrClosedPipe
	}
	i := r.instance
	i.mu.RLock()
	defer i.mu.RUnlock()
	if err := r.authorizeLocked(); err != nil {
		_ = r.closeLocked()
		return nil, false, err
	}
	if r.position != 0 {
		return nil, false, nil
	}
	if owned, ok := r.reader.(interface{ TakeBytes() ([]byte, error) }); ok {
		data, err := owned.TakeBytes()
		if err != nil {
			return nil, false, err
		}
		r.position = int64(len(data))
		return data, true, nil
	}
	return nil, false, nil
}

func (r *objectStream) Read(buffer []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	i := r.instance
	i.mu.RLock()
	defer i.mu.RUnlock()
	if err := r.authorizeLocked(); err != nil {
		_ = r.closeLocked()
		return 0, err
	}
	remaining := max(r.size-r.position, 0)
	if r.size >= 0 && int64(len(buffer)) > remaining {
		buffer = buffer[:remaining+1]
	}
	n, err := r.reader.Read(buffer)
	r.position += int64(n)
	if r.size >= 0 && int64(n) > remaining {
		n = int(remaining)
		if err == nil || err == io.EOF {
			err = errObjectSizeExceeded
		}
	}
	if err == io.EOF && r.position < r.size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		_ = r.closeLocked()
	}
	return n, err
}

func (r *objectStream) closeLocked() error {
	if r.reader == nil {
		return nil
	}
	r.closed = true
	if err := r.reader.Close(); err != nil {
		return err
	}
	r.reader = nil
	return nil
}

func (r *objectStream) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closeLocked()
}

func (r *objectStream) authorizeLocked() error {
	i := r.instance
	if err := i.checkContext(r.context); err != nil {
		return err
	}
	if err := i.checkOpen(); err != nil {
		return err
	}
	return i.checkResource(authority.ObjectRead, policy.Object(r.bucket, r.key))
}

type seekableObjectStream struct {
	*objectStream
	seeker io.Seeker
}

func (r *seekableObjectStream) Seek(offset int64, whence int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	r.instance.mu.RLock()
	defer r.instance.mu.RUnlock()
	if err := r.authorizeLocked(); err != nil {
		_ = r.closeLocked()
		return 0, err
	}
	position, err := r.seeker.Seek(offset, whence)
	if err == nil {
		r.position = position
	}
	return position, err
}
