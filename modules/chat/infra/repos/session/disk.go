//go:build darwin || linux

package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/legrch/farol/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// A write has three answers: nil is done; an error of failure.Refused left the
// record as it was; anything else is unproven, and the record may be either.
const (
	writeRefused  = "CONTEXT_WRITE_REFUSED"
	writeUnproven = "CONTEXT_WRITE_UNPROVEN"
)

// ErrExists refuses a Create over a record that is already there.
var ErrExists = failure.New(failure.Refused, "CONTEXT_RECORD_EXISTS")

const unsafeDirectory = "CONTEXT_STATE_DIRECTORY_UNSAFE"

// Stored is a record as it was read.
type Stored struct {
	Value any
	Data  []byte
}

// Disk reads and writes record files. Its zero value is ready.
type Disk struct {
	// around runs each step of a write. Tests fail or observe one.
	around func(step string, do func() error) error
}

func (d Disk) step(name string, do func() error) error {
	if d.around != nil {
		return d.around(name, do)
	}
	return do()
}

func open(path string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// openRecord never waits on a pipe left at a record's name.
func openRecord(path string) (*os.File, error) {
	return open(path, unix.O_RDONLY|unix.O_NONBLOCK, 0)
}

// private is a file of the current user that no one else can reach, of a
// bounded size and no more than the given number of names.
func private(s unix.Stat_t, maximum int, names uint64) bool {
	return uint32(s.Mode)&unix.S_IFMT == unix.S_IFREG && uint64(s.Nlink) >= 1 && uint64(s.Nlink) <= names &&
		s.Size >= 1 && s.Size <= int64(maximum) && int(s.Uid) == os.Geteuid() && uint32(s.Mode)&0o077 == 0
}

// Read returns the record at path, or false when there is none. It first
// finishes a sealed publication that stopped with its temporary still linked.
func (d Disk) Read(path string, class Class) (Stored, bool, error) {
	for range 2 {
		file, err := openRecord(path)
		if errors.Is(err, unix.ENOENT) {
			return Stored{}, false, nil
		}
		if err != nil {
			return Stored{}, false, err
		}
		stat, err := descriptor.Stat(int(file.Fd()))
		if err == nil && class.Sealed && stat.Nlink == 2 {
			if err := file.Close(); err != nil {
				return Stored{}, false, err
			}
			if err := d.finish(path, class); err != nil {
				return Stored{}, false, err
			}
			continue
		}
		var data []byte
		switch {
		case err != nil:
		case !private(stat, class.Maximum, 1):
			err = Code(class.Code + "_UNSAFE")
		default:
			// A record that grew past its budget after the check is refused.
			if data, err = limit.Read(file, int64(class.Maximum)); errors.Is(err, limit.ErrTooLarge) {
				err = Code(class.Code + "_UNSAFE")
			}
		}
		if closed := file.Close(); err == nil {
			err = closed
		}
		if err != nil {
			return Stored{}, false, err
		}
		value, ok := session.Parse(data)
		if !ok {
			return Stored{}, false, Code(class.Code + "_CORRUPT")
		}
		return Stored{value, data}, true, nil
	}
	return Stored{}, false, Code(class.Code + "_PUBLICATION_INCOMPLETE")
}

// finish removes the one temporary that is a second name of the record.
func (d Disk) finish(path string, class Class) error {
	incomplete := Code(class.Code + "_PUBLICATION_INCOMPLETE")
	file, err := openRecord(path)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := descriptor.Stat(int(file.Fd()))
	if err != nil || stat.Nlink == 1 {
		return err
	}
	if !private(stat, class.Maximum, 2) {
		return incomplete
	}
	directory := filepath.Dir(path)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	prefix := temporaryPrefix(path)
	var matches []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		name := filepath.Join(directory, entry.Name())
		var other unix.Stat_t
		if err := unix.Lstat(name, &other); errors.Is(err, unix.ENOENT) {
			continue
		} else if err != nil {
			return err
		}
		if uint32(other.Mode)&unix.S_IFMT == unix.S_IFREG && descriptor.Same(stat, other) {
			matches = append(matches, name)
		}
	}
	// alone reports whether another reader or the writer already finished.
	alone := func() (bool, error) {
		stat, err := descriptor.Stat(int(file.Fd()))
		return err == nil && stat.Nlink == 1, err
	}
	if len(matches) != 1 {
		if done, err := alone(); done || err != nil {
			return err
		}
		return incomplete
	}
	if err := unix.Unlink(matches[0]); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	if err := d.sync(directory); err != nil {
		return err
	}
	if done, err := alone(); !done {
		if err != nil {
			return err
		}
		return incomplete
	}
	return nil
}

func temporaryPrefix(path string) string { return "." + filepath.Base(path) + ".tmp-" }

func (d Disk) sync(directory string) error { return d.syncStep("directory", directory) }

// Durable makes the names in directory durable.
func (d Disk) Durable(directory string) error { return d.syncStep("parent", directory) }

func (d Disk) syncStep(step, directory string) error {
	return d.step(step, func() error {
		file, err := open(directory, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		err = file.Sync()
		if closed := file.Close(); err == nil {
			err = closed
		}
		return err
	})
}

// Resync makes a record that is already there durable: its bytes, then its
// name. A writer that stopped after naming it may have proven neither.
func (d Disk) Resync(path string) error {
	err := d.step("sync", func() error {
		file, err := openRecord(path)
		if err != nil {
			return err
		}
		return errors.Join(file.Sync(), file.Close())
	})
	if err != nil {
		return err
	}
	return d.sync(filepath.Dir(path))
}

// Hold takes the exclusive kernel lock of directory, waiting at most patience.
// Calling release gives it back. There is no lock file, and no release when
// another kept the lock that long.
func (d Disk) Hold(ctx context.Context, directory string, patience time.Duration) (release func(), err error) {
	file, err := open(directory, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	expired := time.After(patience)
	for {
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { file.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.Join(err, file.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), file.Close())
		case <-expired:
			return nil, file.Close()
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// Directory makes a private directory of the current user, and takes group and
// other access from one that is already there.
func (d Disk) Directory(path string) error {
	err := os.MkdirAll(path, 0o700)
	var stat unix.Stat_t
	if err == nil {
		err = unix.Lstat(path, &stat)
	}
	if err != nil {
		return failure.Wrap(failure.Refused, writeRefused, err)
	}
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFDIR || int(stat.Uid) != os.Geteuid() {
		return failure.New(failure.Refused, unsafeDirectory)
	}
	if uint32(stat.Mode)&0o077 != 0 {
		if err := os.Chmod(path, 0o700); err != nil {
			return failure.Wrap(failure.Refused, writeRefused, err)
		}
	}
	return nil
}

// Private reports whether there is a directory at path, and refuses with code
// one that is not a directory of the current user alone.
func (d Disk) Private(path string, code Code) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); errors.Is(err, unix.ENOENT) {
		return false, nil
	} else if err != nil {
		return false, &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFDIR || int(stat.Uid) != os.Geteuid() || uint32(stat.Mode)&0o077 != 0 {
		return false, code
	}
	return true, nil
}

// Replace publishes data as the record at path, over any earlier one. check
// runs after the data is durable and before it is named; its refusal writes
// nothing.
func (d Disk) Replace(path string, class Class, data []byte, check func() error) error {
	return d.publish(path, class, data, check, false)
}

// Create publishes data only where there is no record, and answers ErrExists
// otherwise.
func (d Disk) Create(path string, class Class, data []byte, check func() error) error {
	return d.publish(path, class, data, check, true)
}

// another reports whether the name is held by a file other than the temporary.
// A link that answered EEXIST may still be the one that made it.
func another(temporary, path string) bool {
	var written, held unix.Stat_t
	return unix.Lstat(temporary, &written) == nil && unix.Lstat(path, &held) == nil && !descriptor.Same(written, held)
}

func (d Disk) publish(path string, class Class, data []byte, check func() error, exclusive bool) error {
	refused := func(err error) error { return failure.Wrap(failure.Refused, writeRefused, err) }
	unproven := func(err error) error { return failure.Wrap(failure.Unknown, writeUnproven, err) }
	if len(data) > class.Maximum {
		return failure.New(failure.Refused, class.Oversized)
	}
	directory := filepath.Dir(path)
	temporary, err := descriptor.Name(filepath.Join(directory, temporaryPrefix(path)), 8, "")
	if err != nil {
		return refused(err)
	}
	var file *os.File
	if err := d.step("create", func() (err error) {
		file, err = open(temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
		return err
	}); err != nil {
		return refused(err)
	}
	named := true
	defer func() {
		if named {
			// Best effort: a temporary left behind is never read as a record.
			_ = d.step("discard", func() error { return unix.Unlink(temporary) })
		}
	}()
	err = d.step("write", func() error {
		_, err := file.Write(data)
		return err
	})
	if err == nil {
		err = d.step("sync", file.Sync)
	}
	if closed := d.step("close", file.Close); err == nil {
		err = closed
	}
	if err != nil {
		return refused(err)
	}
	if check != nil {
		if err := check(); err != nil {
			return failure.Wrap(failure.Refused, err.Error(), err)
		}
	}
	name := os.Rename
	if exclusive {
		name = os.Link
	}
	if err := d.step("publish", func() error { return name(temporary, path) }); err != nil {
		if exclusive && errors.Is(err, unix.EEXIST) && another(temporary, path) {
			return ErrExists
		}
		return unproven(err)
	}
	if exclusive {
		if err := d.step("unlink", func() error { return unix.Unlink(temporary) }); err != nil && !errors.Is(err, unix.ENOENT) {
			return unproven(err)
		}
	}
	named = false
	if err := d.sync(directory); err != nil {
		return unproven(err)
	}
	return nil
}
