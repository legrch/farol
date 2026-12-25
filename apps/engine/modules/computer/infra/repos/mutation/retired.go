//go:build darwin || linux

package mutation

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// Retired are the records under the launch root's mutations that an earlier
// release wrote and nothing writes any more. They are only read.
type Retired struct{ Root string }

// Settled says whether every one of those records is completed or failed. No
// directory is no record. False without an error is a record or a name which
// is not settled; an error is a state that cannot be read, and neither may be
// taken for settled.
func (r Retired) Settled(ctx context.Context) (bool, error) {
	path := filepath.Join(r.Root, "mutations")
	var before unix.Stat_t
	if err := unix.Lstat(path, &before); errors.Is(err, unix.ENOENT) {
		return true, nil
	} else if err != nil || !owned(before, unix.S_IFDIR) {
		return false, unavailable()
	}
	// A link anywhere above it leads to another state than the one asked about.
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return false, unavailable()
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, unavailable()
	}
	directory := os.NewFile(uintptr(fd), "retired-mutations")
	defer func() { _ = directory.Close() }()
	if opened, err := descriptor.Stat(fd); err != nil || !descriptor.Same(opened, before) {
		return false, unavailable()
	}
	names, err := directory.Readdirnames(maxSelfTestInventory + 1)
	if err != nil && err != io.EOF {
		return false, unavailable()
	}
	if len(names) > maxSelfTestInventory {
		return false, nil
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		if !validKey(name) {
			return false, nil
		}
		if settled, err := retiredRecord(fd, name); err != nil || !settled {
			return false, err
		}
	}
	var after unix.Stat_t
	if unix.Lstat(path, &after) != nil {
		return false, unavailable()
	}
	return uint32(after.Mode)&unix.S_IFMT == unix.S_IFDIR && descriptor.Same(before, after) && before.Mtim == after.Mtim, nil
}

// owned reports an object of that kind which only the user of this process
// reads or writes.
func owned(s unix.Stat_t, kind uint32) bool {
	return uint32(s.Mode)&unix.S_IFMT == kind && uint32(s.Mode)&0o077 == 0 && s.Uid == uint32(os.Geteuid())
}

// retiredRecord says whether the one record of that name is settled.
func retiredRecord(directory int, name string) (bool, error) {
	fd, err := unix.Openat(directory, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, unavailable()
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close() }()
	before, err := descriptor.Stat(fd)
	if err != nil || !owned(before, unix.S_IFREG) || before.Nlink != 1 || before.Size < 1 || before.Size > maxRecordBytes {
		return false, unavailable()
	}
	raw, err := limit.Read(file, maxRecordBytes)
	if err != nil {
		return false, unavailable()
	}
	after, err := descriptor.Stat(fd)
	if err != nil {
		return false, unavailable()
	}
	if int64(len(raw)) != before.Size || after.Size != before.Size || after.Mtim != before.Mtim {
		return false, nil
	}
	state, err := decode(raw)
	if err != nil {
		return false, err
	}
	// The earlier release wrote task records alone: another scope under this
	// root is not its state, and nothing here reads it.
	identity := state.Binding().Identity
	if identity.Scope != "" || state.Binding().Scratch != (domain.ScratchBinding{}) {
		return false, unavailable()
	}
	key, err := recordKey(identity)
	if err != nil {
		return false, err
	}
	return key == name && state.Settled(), nil
}
