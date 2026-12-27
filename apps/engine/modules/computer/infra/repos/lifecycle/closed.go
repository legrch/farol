//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"sync"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Claim holds the existing MCP lifetime exclusively. It cannot prepare or
// stop a member and never creates missing evidence of a previous lifetime.
type Claim struct{ state *claimState }

type claimState struct {
	mu              sync.Mutex
	path            string
	root, dir, lock int
	lost, closed    bool
	err             error
}

// ClaimClosed excludes every living member before any admission change.
func (r *Repo) ClaimClosed(ctx context.Context) (*Claim, error) {
	if ctx == nil || ctx.Err() != nil || !canonical(r.root) {
		return nil, domain.ErrUnsafe
	}
	const directory = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(r.root, directory, 0)
	if err != nil {
		return nil, domain.Unverified(err)
	}
	s := &claimState{path: r.root, root: root, dir: -1, lock: -1}
	reject := func(err error) (*Claim, error) { return nil, domain.Unverified(errors.Join(err, s.close())) }
	if !matches(unix.AT_FDCWD, r.root, root, unix.S_IFDIR) {
		return reject(domain.ErrUnsafe)
	}
	s.dir, err = unix.Openat(root, domain.Directory, directory, 0)
	if err != nil {
		return reject(err)
	}
	if !matches(root, domain.Directory, s.dir, unix.S_IFDIR) {
		return reject(domain.ErrUnsafe)
	}
	s.lock, err = unix.Openat(s.dir, domain.Lock, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return reject(err)
	}
	if err = s.check(); err != nil {
		return reject(err)
	}
	if err = unix.Flock(s.lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return reject(err)
	}
	if err = errors.Join(s.check(), ctx.Err()); err != nil {
		return reject(err)
	}
	return &Claim{state: s}, nil
}

func matches(parent int, name string, fd int, want uint32) bool {
	info, ok := descriptor.Named(parent, name, fd)
	if !ok {
		return false
	}
	if want == unix.S_IFREG {
		// The local updater hands this exact file to the owned helper.
		return descriptor.Private(info, unix.S_IFREG, 0600, uint32(os.Geteuid()))
	}
	return kind(info) == want && owned(info)
}

func (s *claimState) check() error {
	if s.lost || s.closed || !canonical(s.path) ||
		!matches(unix.AT_FDCWD, s.path, s.root, unix.S_IFDIR) ||
		!matches(s.root, domain.Directory, s.dir, unix.S_IFDIR) ||
		!matches(s.dir, domain.Lock, s.lock, unix.S_IFREG) {
		s.lost = true
		return domain.ErrLock
	}
	return nil
}

func (c *Claim) Check() error {
	if c == nil || c.state == nil {
		return domain.ErrLock
	}
	s := c.state
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check()
}

// Duplicate retains the exclusive lifetime lock until the caller closes the file.
func (c *Claim) Duplicate() (*os.File, error) {
	if c == nil || c.state == nil {
		return nil, domain.ErrLock
	}
	s := c.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	fd, err := unix.FcntlInt(uintptr(s.lock), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, domain.Unverified(err)
	}
	if err := s.check(); err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	return os.NewFile(uintptr(fd), domain.Lock), nil
}

func (s *claimState) close() error {
	var err error
	for _, fd := range []int{s.lock, s.dir, s.root} {
		if fd >= 0 {
			err = errors.Join(err, unix.Close(fd))
		}
	}
	return err
}

// Release closes only the acquired descriptions, even if a name changed.
func (c *Claim) Release() error {
	if c == nil || c.state == nil {
		return domain.ErrLock
	}
	s := c.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.err = errors.Join(s.check(), s.close())
		s.closed = true
	}
	return s.err
}
