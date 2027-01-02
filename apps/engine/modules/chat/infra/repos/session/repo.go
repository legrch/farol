// Package session is the private context store as TypeScript lays it: the
// directory layout, bounded read and atomic write of its records, and the
// operations that combine them.
package session

// The operations that combine records. Each is done, or its error says by
// failure.Of that nothing was changed (failure.Refused) or that a record may
// have been (failure.Unknown): once the first record of an operation is
// written, no later failure of it is a refusal.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/pkg/descriptor"
)

const (
	rootNotAbsolute = document.Code("CONTEXT_STATE_ROOT_NOT_ABSOLUTE")
	identifierBytes = 16
	// patience: the lock is held for a few reads and the two syncs of a lease.
	patience = 2 * time.Second
)

// instance names this process in the leases it holds, as long as it runs.
var instance = sync.OnceValues(func() (string, error) { return descriptor.Name("", identifierBytes, "") })

// Limits are the budgets a store is opened with.
type Limits = disk.Limits

// Defaults are the budgets of the product.
func Defaults() Limits {
	return disk.Defaults()
}

// Repo is the private context store under one root. A process opens one: what
// excludes two callers of a session stands in it.
type Repo struct {
	layout    disk.Layout
	limits    Limits
	disk      disk.Disk
	processID int64
	instance  string
	alive     func(int64) bool
	// staleRead runs between reading a stale lease and removing it. Tests use
	// it.
	staleRead func()
	// reread runs after the last read of a stale lease, before its removal.
	// Tests use it.
	reread func()
	// contended runs before a call waits for the owner lock. Tests use it.
	contended func()
	// patience bounds the wait for the lock of the state root.
	patience time.Duration
	// owners serializes, inside this process, the operations of one session that
	// read records and then write or remove them. Across processes the admission
	// lease does it. The helpers under these operations take no lock.
	owners sync.Map
	// unsettled holds, by lease path, the token of a lease this store may still
	// hold although no caller has it: its creation answered unproven, or its
	// release failed. The next call takes it back.
	unsettled sync.Map
	// durable holds the directories whose name this store has synced.
	durable disk.Synced
}

// New opens the store under root. It touches nothing.
func New(root string, limits Limits) (*Repo, error) {
	if !filepath.IsAbs(root) {
		return nil, refused(rootNotAbsolute)
	}
	if err := limits.Check(); err != nil {
		return nil, refused(err)
	}
	id, err := instance()
	if err != nil {
		return nil, refused(err)
	}
	return &Repo{
		layout:    disk.Layout{Root: filepath.Clean(root)},
		limits:    limits,
		disk:      disk.Over(disk.Direct),
		processID: int64(os.Getpid()),
		instance:  id,
		alive:     disk.Alive,
		patience:  patience,
	}, nil
}

func (s *Repo) locked(key string) func() {
	lock, _ := s.owners.LoadOrStore(key, &sync.Mutex{})
	mutex := lock.(*sync.Mutex)
	if !mutex.TryLock() {
		if s.contended != nil {
			s.contended()
		}
		mutex.Lock()
	}
	return mutex.Unlock
}

// refused classifies a failure that changed nothing. One already classified
// keeps its answer.
func refused(err error) error {
	var classified *failure.Error
	if err == nil || errors.As(err, &classified) {
		return err
	}
	return failure.Wrap(failure.Refused, err.Error(), err)
}

// unproven classifies a failure after which a record may or may not have
// changed.
func unproven(err error) error {
	if err == nil {
		return nil
	}
	return failure.Wrap(failure.Unknown, err.Error(), err)
}

// unknown reports whether err leaves open that a record was written.
func unknown(err error) bool {
	return err != nil && failure.Of(err) == failure.Unknown
}

func begin(ctx context.Context) error {
	return refused(ctx.Err())
}

func (s *Repo) owner(binding session.Binding) func() {
	return s.locked(filepath.Join(s.layout.Task(binding), ".context-owner"))
}

func (s *Repo) read(path string, class disk.Class) (disk.Stored, bool, error) {
	stored, found, err := s.disk.Read(path, class)
	return stored, found, refused(err)
}

// record reads the record at path with its decoder, or false when there is
// none.
func record[T any](s *Repo, path string, class disk.Class, decode func(any) (T, error)) (T, bool, error) {
	var none T
	stored, found, err := s.read(path, class)
	if err != nil || !found {
		return none, false, err
	}
	value, err := decode(stored.Value)
	if err != nil {
		return none, false, refused(err)
	}
	return value, true, nil
}

// create writes a create-only record, or reports that another holds its name.
func (s *Repo) create(path string, class disk.Class, data []byte, check func() error) (bool, error) {
	err := s.disk.Create(path, class, data, check)
	if errors.Is(err, disk.ErrExists) {
		return false, nil
	}
	return err == nil, err
}

// settled makes a record that is already what was asked durable before the
// answer is done: whoever wrote it may not have.
func (s *Repo) settled(path string) error {
	return unproven(s.disk.Durable(filepath.Dir(path)))
}

// resynced proves a record that an earlier write left; settled is for the one
// this call wrote.
func (s *Repo) resynced(path string) error {
	return unproven(s.disk.Resync(path))
}

// remove deletes a record and makes that durable. There being none is done.
func (s *Repo) remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, missing := os.Lstat(filepath.Dir(path)); errors.Is(missing, fs.ErrNotExist) {
			return nil
		}
		return s.settled(path)
	}
	if err != nil {
		return refused(err)
	}
	return s.settled(path)
}

// names lists a directory, none when it is not there.
func names(directory string) ([]string, error) {
	out, err := disk.Names(directory)
	return out, refused(err)
}

// directory makes each level from the root down to path private and durable.
func (s *Repo) directory(path string) error {
	return refused(s.durable.Make(s.disk, s.layout.Root, path))
}
