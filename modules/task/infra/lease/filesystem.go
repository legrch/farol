//go:build darwin || linux

package lease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// Held is one taken lock: the descriptor that is the lease, and the object it
// locks.
type Held struct {
	mu     sync.Mutex
	file   *os.File
	path   string
	locked unix.Stat_t
}

// Acquire takes the lock. While another holder has it, after every attempt,
// busy is true with no hold and no error.
func (l *Lease) Acquire(ctx context.Context) (held *Held, busy bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := prepare(filepath.Dir(l.path)); err != nil {
		return nil, false, err
	}
	for attempt := 1; ; attempt++ {
		file, err := lock(l.path)
		if errors.Is(err, unix.EWOULDBLOCK) {
			if attempt == attempts {
				return nil, true, nil
			}
			l.wait(ctx.Done(), pause)
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			continue
		}
		if err != nil {
			return nil, false, err
		}
		held, err := l.claim(file)
		if err != nil {
			// Closing the descriptor gives the lock up.
			return nil, false, errors.Join(err, file.Close())
		}
		return held, false, nil
	}
}

// prepare makes the state directory and refuses one that others can reach.
func prepare(directory string) error {
	made := os.MkdirAll(directory, 0o700)
	var info unix.Stat_t
	if err := unix.Lstat(directory, &info); err != nil {
		return errors.Join(ErrUnavailable, made, err)
	}
	if uint32(info.Mode)&unix.S_IFMT != unix.S_IFDIR || !owned(info) {
		return ErrUnsafe
	}
	return nil
}

func owned(info unix.Stat_t) bool {
	return int(info.Uid) == os.Geteuid() && uint32(info.Mode)&0o077 == 0
}

// lock opens the file anew, so that two holders in one process exclude each
// other too, and locks it without waiting. EWOULDBLOCK is returned as it is.
func lock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	switch {
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EISDIR):
		return nil, ErrUnsafe
	case err != nil:
		return nil, errors.Join(ErrUnavailable, err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if !errors.Is(err, unix.EWOULDBLOCK) {
			err = errors.Join(ErrUnavailable, err)
		}
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// claim judges the locked object and writes the record into it.
func (l *Lease) claim(file *os.File) (*Held, error) {
	info, err := descriptor.Stat(int(file.Fd()))
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	if uint32(info.Mode)&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 || !owned(info) {
		return nil, ErrUnsafe
	}
	text, err := l.describe(time.Now())
	if err == nil {
		err = l.write(file, text)
	}
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	return &Held{file: file, path: l.path, locked: info}, nil
}

// Verify refuses once the lease's name no longer leads to the locked file,
// where a later holder could lock another one, and after the release.
func (h *Held) Verify() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file == nil {
		return ErrLost
	}
	var named unix.Stat_t
	if err := unix.Lstat(h.path, &named); err != nil {
		return errors.Join(ErrLost, err)
	}
	if uint32(named.Mode)&unix.S_IFMT != unix.S_IFREG || named.Nlink != 1 || !descriptor.Same(named, h.locked) {
		return ErrLost
	}
	return nil
}

// Release empties the record and closes the descriptor, which gives the lock
// up whatever else fails. The file stays: a removed one would let the next
// holder lock a different file while an older one holds this. A second release
// does nothing.
func (h *Held) Release() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file == nil {
		return nil
	}
	err := h.file.Truncate(0)
	if err == nil {
		err = h.file.Sync()
	}
	if closed := h.file.Close(); err == nil {
		err = closed
	}
	h.file = nil
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	return nil
}
