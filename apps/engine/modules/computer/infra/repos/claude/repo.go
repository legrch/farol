// Package claude stores the pointer to the local connector's live launch.
package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
)

const (
	pointer  = "launch.json"
	lockName = "launch.lock"
)

type Repo struct {
	directory string
	sync      func(int) error
}

var _ repoport.ClaudeLaunch = (*Repo)(nil)

func New(stateDirectory string) (*Repo, error) {
	if !filepath.IsAbs(stateDirectory) || strings.ContainsRune(stateDirectory, 0) {
		return nil, domain.ErrLifecycleRoot
	}
	return &Repo{
		directory: filepath.Join(stateDirectory, "secure-mcp-claude"),
		sync:      unix.Fsync,
	}, nil
}

func (r *Repo) private(dir *durable.Dir) bool {
	info, err := descriptor.Stat(dir.Fd())
	if err != nil || !descriptor.Private(info, unix.S_IFDIR, 0o700, uint32(os.Geteuid())) || dir.Named() != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(r.directory)
	return err == nil && real == r.directory
}

func (r *Repo) open(create bool) (*durable.Dir, error) {
	if create && durable.Make(r.directory) != nil {
		return nil, domain.ErrLifecycleUnsafe
	}
	dir, err := durable.Hold(r.directory)
	if !create && errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, domain.ErrLifecycleUnsafe
	}
	if !r.private(dir) {
		dir.Close()
		return nil, domain.ErrLifecycleUnsafe
	}
	return dir, nil
}

func privateFile(dir *durable.Dir, name string, file *os.File) (unix.Stat_t, bool) {
	info, named := descriptor.Named(dir.Fd(), name, int(file.Fd()))
	return info, named && descriptor.Private(info, unix.S_IFREG, 0o600, uint32(os.Geteuid()))
}

// change keeps the lock from the comparison through the directory sync.
func (r *Repo) change(ctx context.Context, create bool, step func(*durable.Dir) (bool, error)) (err error) {
	if ctx.Err() != nil {
		return domain.ErrLifecycleLock
	}
	dir, err := r.open(create)
	if err != nil || dir == nil {
		return err
	}
	changed := false
	defer func() {
		if dir.Close() != nil && err == nil {
			err = domain.ErrLifecycleUnsafe
		}
		if changed && err != nil {
			err = lifecycle.Doubtful(err)
		}
	}()
	lock, err := dir.Open(lockName, unix.O_RDWR|unix.O_CREAT, 0o600)
	if err != nil {
		return domain.ErrLifecycleLock
	}
	defer func() {
		if lock.Close() != nil && err == nil {
			err = domain.ErrLifecycleLock
		}
	}()
	fd := int(lock.Fd())
	if _, ok := privateFile(dir, lockName, lock); !ok {
		return domain.ErrLifecycleLock
	}
	until, ok := ctx.Deadline()
	if !ok {
		until = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	if descriptor.Flock(descriptor.AwaitPredecessor(ctx, until), fd, unix.LOCK_EX) != nil || ctx.Err() != nil {
		return domain.ErrLifecycleLock
	}
	if _, ok := privateFile(dir, lockName, lock); !ok || !r.private(dir) {
		return domain.ErrLifecycleLock
	}
	changed, err = step(dir)
	if changed && (r.sync(dir.Fd()) != nil || !r.private(dir)) {
		return domain.ErrLifecycleUnsafe
	}
	return err
}
