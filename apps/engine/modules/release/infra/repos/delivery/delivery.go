//go:build darwin || linux

// Package delivery keeps the records and the folders of an update that is brought
// in, under the update root of the profile. Names, modes and forms are those the
// desktop reads and older releases wrote. The bytes of a record are decoded by
// codec; every change is made through the opened update root, so another folder
// that takes its place is not changed.
package delivery

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/trace"
)

// system is the steps that a test can make fail.
type system struct {
	exchange  func(int, string, string) error
	exclusive func(int, string, string) error
	create    func(dir int, name string) (*os.File, error)
	rename    func(fromDir int, from string, toDir int, to string) error
	sync      func(*os.File) error
	unlink    func(dir int, name string, flags int) error
	// clear removes a name with all that is below it.
	clear func(held *os.Root, name string) error
}

// Repo is the disk behind the update root.
type Repo struct {
	system system
	// Only a per-operation copy carries a guard. The shared repository never changes.
	guard func(*os.File) bool
}

func (r *Repo) admitted(dir *os.File) bool { return r.guard == nil || r.guard(dir) }

var (
	_ repo.DeliveryRecords = (*Repo)(nil)
	_ repo.DeliveryFolders = (*Repo)(nil)
)

// New uses the disk of this machine.
func New() *Repo {
	return &Repo{system: system{exchange: exchange, exclusive: exclusive, create: durable.Create, rename: unix.Renameat, sync: (*os.File).Sync, unlink: unix.Unlinkat, clear: (*os.Root).RemoveAll}}
}

// ID is a new name of 32 hexadecimal digits.
func (*Repo) ID() string {
	var random [16]byte
	// crypto/rand never fails: it ends the process instead.
	_, _ = rand.Read(random[:])
	return hex.EncodeToString(random[:])
}

// NoRoom is whether an error is that of a full disk.
func (*Repo) NoRoom(err error) bool {
	return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT)
}

// write gives name a new content whole: a reader sees the old record or the new
// one. An error after the rename says nothing about which it is.
func (r *Repo) write(root, name string, data []byte) error {
	return r.writeOver(root, name, data, "")
}

// writeOver checks the expected bytes through the held directory just before
// publication. The caller must still own the profile and serialize updates:
// the check and the rename are two separate system calls.
func (r *Repo) writeOver(root, name string, data []byte, expected string) error {
	return r.publish(root, name, data, expected, false)
}

func (r *Repo) publish(root, name string, data []byte, expected string, fresh bool) error {
	if len(data) > codec.MaxRecordBytes {
		return codec.Oversized
	}
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	// What a directory was opened for is over by then.
	defer func() { _ = directory.Close() }()
	at := int(directory.Fd())
	if !r.admitted(directory) {
		return errChanged
	}
	temporary := name + "." + r.ID()[:24]
	trace.Step("write " + name)
	file, err := r.system.create(at, temporary)
	if err != nil {
		return err
	}
	if err = durable.Write(file, data, func() error { return r.system.sync(file) }); err == nil {
		if expected != "" {
			current, _, readErr := Read(at, name)
			if readErr != nil || current == nil || digestOf(current) != expected {
				err = errors.Join(errChanged, readErr)
			}
		}
		if err == nil && !r.admitted(directory) {
			err = errChanged
		}
		if err == nil {
			trace.Step("rename " + name)
			if fresh {
				err = r.system.exclusive(at, temporary, name)
			} else {
				err = r.system.rename(at, temporary, at, name)
			}
		}
	}
	if err != nil {
		// The name is this call's own, and on a full disk it holds room that the
		// next attempt needs.
		return errors.Join(err, r.system.unlink(at, temporary, 0))
	}
	return r.system.sync(directory)
}

// read is the record of that name; nil without an error only when there is none.
// The time is when those bytes were written.
func (r *Repo) read(root, name string) ([]byte, time.Time, error) {
	directory, err := stage.Private(root)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = directory.Close() }()
	return Read(int(directory.Fd()), name)
}

// Read is the private file of that name in the directory that at holds open, read
// as a record is; nil without an error only when there is none.
func Read(at int, name string) ([]byte, time.Time, error) {
	return ReadUpTo(at, name, codec.MaxRecordBytes)
}

// ReadUpTo is Read for a record that may have so many bytes.
func ReadUpTo(at int, name string, most int64) ([]byte, time.Time, error) {
	fd, err := unix.Openat(at, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, time.Time{}, nil
	} else if errors.Is(err, unix.ELOOP) {
		// A link, which is no record.
		return nil, time.Time{}, codec.Invalid
	} else if err != nil {
		return nil, time.Time{}, err
	}
	file := os.NewFile(uintptr(fd), name)
	// It was only read.
	defer func() { _ = file.Close() }()
	var before, after, named unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return nil, time.Time{}, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o077 != 0 || before.Nlink != 1 ||
		int(before.Uid) != os.Getuid() || before.Size > most {
		return nil, time.Time{}, codec.Invalid
	}
	// One byte more shows a file that grew.
	data, err := io.ReadAll(io.LimitReader(file, before.Size+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := errors.Join(unix.Fstat(fd, &after), unix.Fstatat(at, name, &named, unix.AT_SYMLINK_NOFOLLOW)); err != nil {
		return nil, time.Time{}, err
	}
	if int64(len(data)) != before.Size || !same(before, after) || !same(before, named) {
		return nil, time.Time{}, codec.Invalid
	}
	return data, time.Unix(before.Mtim.Unix()), nil
}

func same(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mode == b.Mode && a.Nlink == b.Nlink && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// absent is whether certainly nothing has that name.
func (r *Repo) absent(root, name string) bool {
	directory, err := stage.Private(root)
	if err != nil {
		return false
	}
	defer func() { _ = directory.Close() }()
	return r.absentIn(int(directory.Fd()), name)
}

func (*Repo) absentIn(at int, name string) bool {
	var info unix.Stat_t
	return errors.Is(unix.Fstatat(at, name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

// remove takes a record away, for good once it returns.
func (r *Repo) remove(root, name string) error {
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	return r.drop(directory, name)
}

func (r *Repo) drop(directory *os.File, name string) error {
	trace.Step("unlink " + name)
	if err := r.system.unlink(int(directory.Fd()), name, 0); err != nil {
		return err
	}
	return r.system.sync(directory)
}

// retireWitness never unlinks a protocol name. The owner holds the profile
// claim throughout. Move to a fresh private name, check the displaced bytes
// and the pinned inode, and require proof that this inode lost its only link.
// A replacement at the protocol name is left intact and prevents success.
func (r *Repo) retireWitness(parent *os.File, name, digest string, current func() bool) error {
	at := int(parent.Fd())
	fd, err := unix.Openat(at, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var before unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || !current() {
		return errChanged
	}
	private := retirementPrefix + r.ID()
	trace.Step("retire " + name)
	if err = r.system.exclusive(at, name, private); err != nil {
		return errChanged
	}
	restore := func() error {
		// Exclusive restoration can never replace a newly arrived witness.
		return errors.Join(errChanged, r.system.exclusive(at, private, name), r.system.sync(parent))
	}
	var held, named unix.Stat_t
	data, _, err := Read(at, private)
	if err != nil || data == nil || digestOf(data) != digest || !current() || !r.absentIn(at, name) || unix.Fstat(fd, &held) != nil || unix.Fstatat(at, private, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !same(held, named) || held.Nlink != 1 || held.Dev != before.Dev || held.Ino != before.Ino {
		return restore()
	}
	if err = r.system.unlink(at, private, 0); err != nil {
		return restore()
	}
	if unix.Fstat(fd, &held) != nil || held.Nlink != 0 || !r.absentIn(at, private) || !r.absentIn(at, name) || !current() {
		return errChanged
	}
	return nil
}

const retirementPrefix = ".retiring-record-"

// An incomplete move is never inferred to be a completed retirement.
// Claim supplies its own freshly opened directory description.
func noRetirement(directory *os.File) bool {
	for {
		names, err := directory.Readdirnames(64)
		for _, name := range names {
			if strings.HasPrefix(name, retirementPrefix) {
				return false
			}
		}
		if err != nil {
			return errors.Is(err, io.EOF)
		}
	}
}
