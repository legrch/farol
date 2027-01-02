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

// Private, descriptor-relative WAL under the existing access lifetime lock.
// The lock file also contains a one-byte existence witness: loss of the WAL
// after one confirmed intent never silently restores a legacy empty journal.
const transitionName = "computer-transition.json"
const journalMarker = "J"

// JournalMarked reports the lock's witness of the transition journal.
func (d *Disk) JournalMarked() (bool, error) {
	if err := d.check(); err != nil {
		return false, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(d.lock, &info); err != nil || info.Size < 0 || info.Size > 1 {
		return false, fault.Refuse(err)
	}
	if info.Size == 0 {
		return false, nil
	}
	var b [1]byte
	if n, e := unix.Pread(d.lock, b[:], 0); e != nil || n != 1 || string(b[:]) != journalMarker {
		return false, fault.Refuse(e)
	}
	return true, nil
}

// MarkJournal makes the lock's witness of the transition journal durable.
func (d *Disk) MarkJournal() error {
	current, err := d.JournalMarked()
	if err != nil {
		return err
	}
	if current {
		return nil
	}
	if n, e := unix.Pwrite(d.lock, []byte(journalMarker), 0); e != nil || n != 1 {
		return fault.Unknown(e)
	}
	if e := unix.Fsync(d.lock); e != nil {
		return fault.Unknown(e)
	}
	ok, e := d.JournalMarked()
	if e != nil || !ok {
		return fault.Unknown(e)
	}
	return nil
}

// ReadJournal is the bytes of the transition journal, or os.ErrNotExist.
func (d *Disk) ReadJournal() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, e := unix.Openat(d.dir, transitionName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if e != nil {
		return nil, fault.Refuse(e)
	}
	f := os.NewFile(uintptr(fd), transitionName)
	defer func() {
		if closed := d.closeFile(f); closed != nil {
			raw, err = nil, fault.Refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size < 1 || before.Size > document.TransitionMaxBytes {
		return nil, fault.Refuse(e)
	}
	raw, e = limit.Read(f, document.TransitionMaxBytes)
	if e != nil {
		return nil, fault.Refuse(e)
	}
	after, e := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || !descriptor.Stable(before, after) {
		return nil, fault.Refuse(e)
	}
	if e = unix.Fstatat(d.dir, transitionName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil || !descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, fault.Refuse(e)
	}
	if e = d.check(); e != nil {
		return nil, e
	}
	return raw, nil
}

// QualifyJournal is restart-current fsync, directory fsync, exact readback;
// no logical effect, prior caller acknowledgement or grant is replayed.
func (d *Disk) QualifyJournal(raw []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, e := unix.Openat(d.dir, transitionName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return fault.Refuse(e)
	}
	f := os.NewFile(uintptr(fd), transitionName)
	defer func() {
		if closeErr := d.closeFile(f); closeErr != nil {
			err = fault.Refuse(err, closeErr)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(raw)) {
		return fault.Refuse(e)
	}
	bytesRead, e := limit.Read(f, document.TransitionMaxBytes)
	after, statErr := descriptor.Stat(fd)
	if e != nil || statErr != nil || !bytes.Equal(bytesRead, raw) || !descriptor.Stable(before, after) {
		return fault.Refuse(e, statErr)
	}
	if err = d.operations.SyncSnapshot(fd); err != nil {
		return fault.Unknown(err)
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	last, e := d.ReadJournal()
	if e != nil || !bytes.Equal(last, raw) {
		return fault.Unknown(e)
	}
	return nil
}
