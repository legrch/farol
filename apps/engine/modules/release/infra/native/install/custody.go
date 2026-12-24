package install

import (
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// custody is the installer custody directory with its exclusive lock held.
type custody struct {
	dir   string
	lock  *os.File
	flush func(*os.File) error
}

// OpenCustody creates or reuses the private custody directory and takes its
// lock without waiting. A held lock is INSTALL_BUSY.
func (f Files) OpenCustody(dir string) (client.InstallCustody, error) {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, installdomain.New(installdomain.CustodyUnavailable)
	}
	if err := privateDirectory(dir); err != nil {
		return nil, err
	}
	lockFD, err := unix.Open(filepath.Join(dir, "lock"), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, installdomain.New(installdomain.CustodyUnavailable)
	}
	lock := os.NewFile(uintptr(lockFD), "installer-lock")
	lockInfo, err := lock.Stat()
	if err != nil || !lockInfo.Mode().IsRegular() || lockInfo.Mode().Perm() != 0600 {
		lock.Close()
		return nil, installdomain.New(installdomain.CustodyUnavailable)
	}
	lockStat, ok := lockInfo.Sys().(*syscall.Stat_t)
	if !ok || lockStat.Uid != uint32(os.Geteuid()) {
		lock.Close()
		return nil, installdomain.New(installdomain.CustodyUnavailable)
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, installdomain.New(installdomain.Busy)
	}
	flush := f.flush
	if flush == nil {
		flush = (*os.File).Sync
	}
	return &custody{dir: dir, lock: lock, flush: flush}, nil
}

// Previous reads current.json: absent, or a private regular file of this
// user of at most 4096 bytes. Anything else leaves the previous outcome
// unknown.
func (c *custody) Previous() ([]byte, bool, error) {
	path := filepath.Join(c.dir, "current.json")
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, installdomain.New(installdomain.PreviousOutcomeUnknown)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	s, err := f.Stat()
	if err != nil || !s.Mode().IsRegular() || s.Mode().Perm() != 0600 || s.Size() > 4096 {
		return nil, false, installdomain.New(installdomain.PreviousOutcomeUnknown)
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return nil, false, installdomain.New(installdomain.PreviousOutcomeUnknown)
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 {
		return nil, false, installdomain.New(installdomain.PreviousOutcomeUnknown)
	}
	return b, true, nil
}

// Write replaces current.json with record through a fresh synced temporary
// file and syncs the directory. A failure before the rename changed nothing;
// a failure from the rename on leaves the replacement unknown. Neither leaves
// the temporary: after a rename that did take effect the name is already gone.
func (c *custody) Write(id string, record []byte) error {
	tmp := filepath.Join(c.dir, "."+id+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return installdomain.New(installdomain.CustodyUnavailable)
	}
	_, err = f.Write(record)
	if err == nil {
		err = c.flush(f)
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		// This call made the file, and nothing else names it.
		os.Remove(tmp)
		return installdomain.New(installdomain.CustodyUnavailable)
	}
	if err = os.Rename(tmp, filepath.Join(c.dir, "current.json")); err != nil {
		os.Remove(tmp)
		return installdomain.New(installdomain.CustodyOutcomeUnknown)
	}
	d, err := os.Open(c.dir)
	if err != nil {
		return installdomain.New(installdomain.CustodyOutcomeUnknown)
	}
	defer d.Close()
	if d.Sync() != nil {
		return installdomain.New(installdomain.CustodyOutcomeUnknown)
	}
	return nil
}

// Close releases the lock and then closes it.
func (c *custody) Close() error {
	unlock := unix.Flock(int(c.lock.Fd()), unix.LOCK_UN)
	return errors.Join(unlock, c.lock.Close())
}
