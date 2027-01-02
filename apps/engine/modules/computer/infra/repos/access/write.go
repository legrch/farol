package access

import (
	"bytes"
	"errors"
	"os"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// The first snapshot until it takes the store's name. One name, so a create
// clears what an interrupted one left and nothing of it stays in the root.
const firstName = ".computer-access-first.tmp"

// unserved refuses where something only a served profile leaves stands without
// its store: the lock's transition mark, or a journal or its witness. A store
// made there would overlay a former life with an empty one.
func (d *disk) unserved() error {
	if marked, err := d.journalMarked(); err != nil || marked {
		return refuse(unix.EEXIST, err)
	}
	for _, name := range []string{
		transitionName, stopLedgerName, stopWitnessName,
		// The connection checks of an earlier build, left unread.
		"computer-connection-check.json", "computer-connection-check.present",
		"computer-connection-check-history.json", "computer-connection-check-history.present",
	} {
		var info unix.Stat_t
		if err := unix.Fstatat(d.dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return refuse(unix.EEXIST, err)
		}
	}
	return nil
}

// create publishes the first snapshot and never replaces a file. It is written
// and synced under a private name and only then given the store's, so that no
// part of a store is ever at that name: a start that was killed, or met a full
// disk, leaves at most that private file, and the next create goes through. A
// store that is that very snapshot is what this create would publish: a core
// that still ran when the desktop chose to create made it.
func (d *disk) create(raw []byte) error {
	if err := d.check(); err != nil {
		return err
	}
	// Alone under the held lock, so what is absent stays absent until the rename.
	var standing unix.Stat_t
	if err := unix.Fstatat(d.dir, stateName, &standing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		if err != nil {
			return refuse(err)
		}
		held, err := d.read()
		if err != nil || !bytes.Equal(held, raw) {
			return refuse(unix.EEXIST, err)
		}
		return nil
	}
	if err := d.unserved(); err != nil {
		return err
	}
	if err := unix.Unlinkat(d.dir, firstName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return refuse(err)
	}
	fd, err := unix.Openat(d.dir, firstName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return refuse(err)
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
		return refuse(err, unix.Unlinkat(d.dir, firstName, 0))
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	return nil
}

// A current-consent refusal before rename is known and leaves Store usable for
// safe observation/retirement. This classification never covers an attempted
// publication or an error after it.
type publicationRefusal struct {
	cause error
}

func (e *publicationRefusal) Error() string {
	return unavailable().Error()
}

func (e *publicationRefusal) Unwrap() error {
	return errors.Join(unavailable(), e.cause)
}

// Kind is Refused to keep the wire status refused with COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing it to Unavailable is a separate error-migration decision.
func (e *publicationRefusal) Kind() kernel.Kind {
	if e == nil {
		return kernel.Unknown
	}
	return kernel.Refused
}

func (d *disk) writeWithPublication(raw []byte, expected [32]byte, withPublication func(func() error) error) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	name, err := descriptor.Name(".computer-access-", 16, ".tmp")
	if err != nil {
		return refuse(err)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return refuse(err)
	}
	f := os.NewFile(uintptr(fd), name)
	attempted, renamed := false, false
	defer func() {
		if !renamed {
			if removed := unix.Unlinkat(d.dir, name, 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
				if attempted {
					err = &CommitFailure{
						Unknown: true,
						cause:   errors.Join(err, removed),
					}
				} else {
					err = refuse(err, removed)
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
		return refuse(err, closed)
	}
	if err = d.check(); err != nil {
		return err
	}
	current, err := d.read()
	if err != nil || digest(current) != expected {
		return refuse(err)
	}
	// store is already locked. Acquire any current owner gates only at final
	// publication, in store -> owner order; never acquire store inside them.
	calls, publicationClosed := 0, false
	var publicationErr error
	publish := func() error {
		if publicationClosed {
			return unavailable()
		}
		calls++
		if calls != 1 {
			return unavailable()
		}
		attempted = true
		if renameErr := unix.Renameat(d.dir, name, d.dir, stateName); renameErr != nil {
			publicationErr = &CommitFailure{
				Unknown: true,
				cause:   renameErr,
			}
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
		return &publicationRefusal{cause: err}
	}
	// Once rename was attempted, a lost/malformed guard acknowledgement or any
	// durability/readback failure remains UNKNOWN, even with visible new bytes.
	if err != nil || calls != 1 || publicationErr != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   errors.Join(err, publicationErr),
		}
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	current, err = d.read()
	if err != nil || digest(current) != digest(raw) {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	return nil
}

// confirm is a mandatory restore durability/reconciliation barrier. Observing
// a visible rename alone cannot enable authority after publication uncertainty.
// It never changes bytes, revision, participants or approval and never replays
// the original update/admission. The assembler receives no usable owner until
// both native syncs and the exact post-sync observation have succeeded.
func (d *disk) confirm(expected []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(err)
	}
	file := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(expected)) {
		return refuse(err)
	}
	raw, err := limit.Read(file, maxReadStateBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || statErr != nil || !bytes.Equal(raw, expected) || !descriptor.Stable(before, after) {
		return refuse(err, statErr)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return refuse(err)
	}
	if err = d.check(); err != nil {
		return err
	}
	if err = d.syncSnapshot(fd); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	if err = d.syncDirectory(d.dir); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	after, err = descriptor.Stat(fd)
	if err != nil || !descriptor.Stable(before, after) {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	if err = d.check(); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	current, err := d.read()
	if err != nil || !bytes.Equal(current, expected) {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	return nil
}
