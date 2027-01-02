//go:build darwin || linux

package operation

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/limit"
)

// directoryHandle gives the held directory the errors of this store.
type directoryHandle struct {
	held *durable.Dir
}

// openFolder opens a directory of this user that is no symbolic link. It is made
// if absent, and the access of others is taken back.
func openFolder(path string) (folder, error) {
	err := durable.Private(path)
	if errors.Is(err, durable.ErrForeign) {
		return nil, repoport.ErrOperationUnsafe
	}
	if err != nil {
		return nil, unreadable(err)
	}
	held, err := durable.Hold(path)
	if err != nil {
		return nil, unreadable(err)
	}
	return directoryHandle{held}, nil
}

// named refuses a directory that its path no longer names: no reader would find
// what was written into it.
func (d directoryHandle) named() error {
	err := d.held.Named()
	if errors.Is(err, durable.ErrMoved) {
		return repoport.ErrOperationUnsafe
	}
	if err != nil {
		return unreadable(err)
	}
	return nil
}

func (d directoryHandle) stat(name string) (entry, error) {
	info, err := d.held.Stat(name)
	if errors.Is(err, unix.ENOENT) {
		return entry{}, fs.ErrNotExist
	}
	if err != nil {
		return entry{}, unreadable(err)
	}
	return describe(info), nil
}

func describe(info unix.Stat_t) entry {
	return entry{
		device:  uint64(info.Dev),
		inode:   uint64(info.Ino),
		mode:    uint32(info.Mode),
		user:    info.Uid,
		group:   info.Gid,
		changed: info.Ctim.Nano(),
		size:    info.Size,
		private: descriptor.Plain(info),
	}
}

// private opens a file for reading and judges what it opened, never the name.
func (d directoryHandle) private(name string) (*os.File, error) {
	opened, err := d.held.Open(name, unix.O_RDONLY, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, fs.ErrNotExist
	case errors.Is(err, unix.ELOOP):
		return nil, repoport.ErrOperationUnsafe
	case err != nil:
		return nil, unreadable(err)
	}
	info, err := descriptor.Stat(int(opened.Fd()))
	switch {
	case err != nil:
		return nil, unreadable(errors.Join(err, opened.Close()))
	case !describe(info).private:
		return nil, errors.Join(repoport.ErrOperationUnsafe, opened.Close())
	}
	return opened, nil
}

func (d directoryHandle) read(name string) ([]byte, error) {
	opened, err := d.private(name)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	data, err := limit.Read(opened, operation.RecordBytes)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, repoport.ErrOperationCorrupt
	}
	if err != nil {
		return nil, unreadable(err)
	}
	return data, nil
}

func (d directoryHandle) flush(name string) error {
	opened, err := d.private(name)
	if err != nil {
		return err
	}
	return errors.Join(opened.Sync(), opened.Close())
}

func (d directoryHandle) create(name string) (file, error) {
	// The mask of the process must not decide the mode of the stored file.
	created, err := d.held.Create(name)
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (d directoryHandle) rename(from, to string) error {
	return d.held.Rename(from, to)
}

func (d directoryHandle) remove(name string) error {
	return d.held.Remove(name)
}

func (d directoryHandle) sync() error {
	return d.held.Sync()
}

func (d directoryHandle) close() error {
	return d.held.Close()
}
