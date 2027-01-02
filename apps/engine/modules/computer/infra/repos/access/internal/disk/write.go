package disk

import (
	"bytes"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// The first snapshot until it takes the store's name. One name, so a create
// clears what an interrupted one left and nothing of it stays in the root.
const firstName = ".computer-access-first.tmp"

// unserved refuses where something only a served profile leaves stands without
// its store: the lock's transition mark, or a journal or its witness. A store
// made there would overlay a former life with an empty one.
func (d *Disk) unserved() error {
	if marked, err := d.JournalMarked(); err != nil || marked {
		return fault.Refuse(unix.EEXIST, err)
	}
	for _, name := range []string{
		transitionName, stopLedgerName, stopWitnessName,
		// The connection checks of an earlier build, left unread.
		"computer-connection-check.json", "computer-connection-check.present",
		"computer-connection-check-history.json", "computer-connection-check-history.present",
	} {
		var info unix.Stat_t
		if err := unix.Fstatat(d.dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return fault.Refuse(unix.EEXIST, err)
		}
	}
	return nil
}

// Create publishes the first snapshot and never replaces a file. It is written
// and synced under a private name and only then given the store's, so that no
// part of a store is ever at that name: a start that was killed, or met a full
// disk, leaves at most that private file, and the next create goes through. A
// store that is that very snapshot is what this create would publish: a core
// that still ran when the desktop chose to create made it.
func (d *Disk) Create(raw []byte) error {
	if err := d.check(); err != nil {
		return err
	}
	// Alone under the held lock, so what is absent stays absent until the rename.
	var standing unix.Stat_t
	if err := unix.Fstatat(d.dir, stateName, &standing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		if err != nil {
			return fault.Refuse(err)
		}
		held, err := d.Read()
		if err != nil || !bytes.Equal(held, raw) {
			return fault.Refuse(unix.EEXIST, err)
		}
		return nil
	}
	if err := d.unserved(); err != nil {
		return err
	}
	if err := unix.Unlinkat(d.dir, firstName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return fault.Refuse(err)
	}
	fd, err := unix.Openat(d.dir, firstName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return fault.Refuse(err)
	}
	f := os.NewFile(uintptr(fd), firstName)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, d.closeFile(f)); err == nil {
		err = descriptor.RenameNew(d.dir, firstName, stateName)
	}
	if err != nil {
		return fault.Refuse(err, unix.Unlinkat(d.dir, firstName, 0))
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	if err = d.check(); err != nil {
		return fault.Unknown(err)
	}
	return nil
}

// WriteWithPublication replaces the snapshot whose digest is expected, running
// the one rename under withPublication where it is given.
func (d *Disk) WriteWithPublication(raw []byte, expected [32]byte, withPublication func(func() error) error) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	name, err := descriptor.Name(".computer-access-", 16, ".tmp")
	if err != nil {
		return fault.Refuse(err)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return fault.Refuse(err)
	}
	f := os.NewFile(uintptr(fd), name)
	attempted, renamed := false, false
	defer func() {
		if !renamed {
			if removed := unix.Unlinkat(d.dir, name, 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
				if attempted {
					err = fault.Unknown(errors.Join(err, removed))
				} else {
					err = fault.Refuse(err, removed)
				}
			}
		}
	}()
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	closed := d.closeFile(f)
	if err != nil || closed != nil {
		return fault.Refuse(err, closed)
	}
	if err = d.check(); err != nil {
		return err
	}
	current, err := d.Read()
	if err != nil || Digest(current) != expected {
		return fault.Refuse(err)
	}
	// store is already locked. Acquire any current owner gates only at final
	// publication, in store -> owner order; never acquire store inside them.
	calls, publicationClosed := 0, false
	var publicationErr error
	publish := func() error {
		if publicationClosed {
			return fault.Unavailable()
		}
		calls++
		if calls != 1 {
			return fault.Unavailable()
		}
		attempted = true
		if renameErr := unix.Renameat(d.dir, name, d.dir, stateName); renameErr != nil {
			publicationErr = fault.Unknown(renameErr)
		} else {
			renamed = true
		}
		return publicationErr
	}
	if withPublication == nil {
		err = publish()
	} else {
		err = withPublication(publish)
	}
	publicationClosed = true
	if !attempted {
		return fault.RefusePublication(err)
	}
	// Once rename was attempted, a lost/malformed guard acknowledgement or any
	// durability/readback failure remains UNKNOWN, even with visible new bytes.
	if err != nil || calls != 1 || publicationErr != nil {
		return fault.Unknown(errors.Join(err, publicationErr))
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	if err = d.check(); err != nil {
		return fault.Unknown(err)
	}
	current, err = d.Read()
	if err != nil || Digest(current) != Digest(raw) {
		return fault.Unknown(err)
	}
	return nil
}

// Confirm is a mandatory restore durability/reconciliation barrier. Observing
// a visible rename alone cannot enable authority after publication uncertainty.
// It never changes bytes, revision, participants or approval and never replays
// the original update/admission. The assembler receives no usable owner until
// both native syncs and the exact post-sync observation have succeeded.
func (d *Disk) Confirm(expected []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fault.Refuse(err)
	}
	file := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = fault.Refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(expected)) {
		return fault.Refuse(err)
	}
	raw, err := limit.Read(file, document.MaxReadStateBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || statErr != nil || !bytes.Equal(raw, expected) || !descriptor.Stable(before, after) {
		return fault.Refuse(err, statErr)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return fault.Refuse(err)
	}
	if err = d.check(); err != nil {
		return err
	}
	if err = d.operations.SyncSnapshot(fd); err != nil {
		return fault.Unknown(err)
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	after, err = descriptor.Stat(fd)
	if err != nil || !descriptor.Stable(before, after) {
		return fault.Unknown(err)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return fault.Unknown(err)
	}
	if err = d.check(); err != nil {
		return fault.Unknown(err)
	}
	current, err := d.Read()
	if err != nil || !bytes.Equal(current, expected) {
		return fault.Unknown(err)
	}
	return nil
}
