// Package task keeps one profile's Task journal in a file. It stores and reads;
// app/capabilities/admission decides what a turn may do over it.
package task

import (
	"context"
	"sync"
	"sync/atomic"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

// FilesystemRoot is an existing, canonical, private Task-only directory approved
// and measured by boot for its selected ProfileID. Device/Inode bind the opened directory, not a caller's
// path assertion. This adapter creates no parents, migrates no legacy state and
// discovers no HOME, profile, credentials, provider or installed application.
type FilesystemRoot struct {
	ProfileID string
	Path      string
	Device    uint64
	Inode     uint64
}

// Filesystem implements the existing Task journal through one atomic image and
// an OS-held exclusive lease. Every task Owner for this profile must share this
// instance; direct writers are prohibited. No retry, marker removal, stale-lock
// stealing or automatic corruption recovery occurs after unknown publication.
// A retained canonical receipt remains readable while writes are fenced; missing
// IDs in that state are unknown, never proof that another dispatch is safe.
// Boot must Fence all selected Task routes before closing the journal/backend.
// Native durability/locking needs separate host acceptance; logic fakes are not
// evidence of fsync, physical ownership, crash persistence or process isolation.
type Filesystem struct {
	chosen  string
	mu      sync.Mutex
	storage filesystemStorage
	closed  bool
	// Set under mu and read without it, since mu is held across IO.
	fenced     atomic.Bool
	unreadable atomic.Bool
}

func (j *Filesystem) IsFenced() bool {
	return j.fenced.Load()
}

func (j *Filesystem) IsUnreadable() bool {
	return j.unreadable.Load()
}

func (j *Filesystem) damaged() (*filesystemImage, error) {
	j.fenced.Store(true)
	j.unreadable.Store(true)
	return nil, domain.ErrUnknown
}

var _ repoport.AdmissionJournal = (*Filesystem)(nil)

// OpenFilesystem takes one exclusive lease of the approved root. Existing
// partial publication is inspected without repair; a valid canonical image may
// be returned for retained queries with all writes fenced. Invalid/missing data
// is an error. A fresh empty directory is initialized durably before return.
func OpenFilesystem(root FilesystemRoot) (*Filesystem, error) {
	storage, err := openFilesystemStorage(root)
	if err != nil {
		return nil, err
	}
	j, err := newFilesystem(storage, root.ProfileID)
	if err != nil {
		if storage.Close() != nil {
			return nil, domain.ErrUnknown
		}
		return nil, err
	}
	return j, nil
}

// OpenSelected opens the journal over a profile's already qualified Task child,
// held to the identity that qualification saw.
func OpenSelected(root profile.Root) (*Filesystem, error) {
	return OpenFilesystem(selectedRoot(root))
}

func selectedRoot(root profile.Root) FilesystemRoot {
	return FilesystemRoot{
		ProfileID: root.ProfileID,
		Path:      root.Path,
		Device:    root.Device,
		Inode:     root.Inode,
	}
}

// The unexported storage seam supports hermetic logic/fault tests; production
// OpenFilesystem always supplies the native private-root implementation.
type filesystemStorage interface {
	Read() ([]byte, bool, error)
	Publish([]byte) error
	Close() error
}

func newFilesystem(storage filesystemStorage, chosen string) (*Filesystem, error) {
	if storage == nil || !task.ID(chosen) {
		return nil, domain.ErrUnavailable
	}
	j := &Filesystem{
		storage: storage,
		chosen:  chosen,
	}
	_, err := j.load(context.Background())
	if err != nil {
		return nil, err
	}
	return j, nil
}
func (j *Filesystem) load(ctx context.Context) (*filesystemImage, error) {
	if j.closed {
		return nil, domain.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bytes, uncertain, err := j.storage.Read()
	if uncertain {
		j.fenced.Store(true)
	}
	if err != nil {
		return j.damaged()
	}
	image, err := filesystemDecode(bytes)
	if err != nil || image.ProfileID != j.chosen {
		return j.damaged()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return image, nil
}
func (j *Filesystem) update(ctx context.Context, change func(*filesystemImage) (bool, error)) error {
	return j.updateWithin(ctx, filesystemMaxBytes, change)
}

// updateWithin is update for a change that may leave no more than size bytes.
func (j *Filesystem) updateWithin(ctx context.Context, size int, change func(*filesystemImage) (bool, error)) error {
	image, err := j.load(ctx)
	if err != nil {
		return err
	}
	if j.fenced.Load() {
		return domain.ErrUnknown
	}
	changed, err := change(image)
	if err != nil || !changed {
		return err
	}
	if image.Revision == ^uint64(0) {
		return domain.ErrUnavailable
	}
	image.Revision++
	bytes, err := filesystemEncode(image)
	if err != nil {
		return err
	}
	if len(bytes) > size {
		return domain.ErrFull
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := j.storage.Publish(bytes); err != nil {
		j.fenced.Store(true)
		return domain.ErrUnknown
	}
	if ctx.Err() != nil {
		j.fenced.Store(true)
		return domain.ErrUnknown
	}
	return nil
}

func (j *Filesystem) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return domain.ErrUnavailable
	}
	j.closed = true
	j.fenced.Store(true)
	if j.storage.Close() != nil {
		return domain.ErrUnknown
	}
	return nil
}
