package disk

import (
	"bytes"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// This record family shares the existing access Store's lifetime flock and
// mutex. Its independent first-presence witness never changes the C4 lock byte.
const stopLedgerName = "computer-stop-prerequisite.json"
const stopWitnessName = "computer-stop-prerequisite.present"
const stopWitnessPayload = "P\n"

// StopWitness is a separate protected, permanently retained first-presence
// observation. A malformed marker is never interpreted as an absent marker.
func (d *Disk) StopWitness() (present bool, err error) {
	if err = d.check(); err != nil {
		return false, err
	}
	fd, e := unix.Openat(d.dir, stopWitnessName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return false, nil
	}
	if e != nil {
		return false, fault.Refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopWitnessName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			present, err = false, fault.Refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(stopWitnessPayload)) {
		return false, fault.Refuse(e)
	}
	raw, e := limit.Read(file, int64(len(stopWitnessPayload)))
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || string(raw) != stopWitnessPayload || !descriptor.Stable(before, after) {
		return false, fault.Refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopWitnessName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return false, fault.Refuse(e)
	}
	if e = d.check(); e != nil {
		return false, e
	}
	return true, nil
}

// ReadStopLedger is the bytes of the Stop ledger, or os.ErrNotExist.
func (d *Disk) ReadStopLedger() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, e := unix.Openat(d.dir, stopLedgerName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if e != nil {
		return nil, fault.Refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopLedgerName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			raw, err = nil, fault.Refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) ||
		before.Size < 1 || before.Size > document.StopLedgerMaxBytes {
		return nil, fault.Refuse(e)
	}
	raw, e = limit.Read(file, document.StopLedgerMaxBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || len(raw) == 0 ||
		!descriptor.Stable(before, after) {
		return nil, fault.Refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopLedgerName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, fault.Refuse(e)
	}
	if e = d.check(); e != nil {
		return nil, e
	}
	return raw, nil
}

// QualifyStopLedger observes CURRENT durability after restart without changing
// an original effect, reconstructing caller delivery or completing a phase.
func (d *Disk) QualifyStopLedger(expected []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, e := unix.Openat(d.dir, stopLedgerName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return fault.Refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopLedgerName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = fault.Refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(expected)) {
		return fault.Refuse(e)
	}
	actual, e := limit.Read(file, document.StopLedgerMaxBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || !bytes.Equal(actual, expected) || !descriptor.Stable(before, after) {
		return fault.Refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopLedgerName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return fault.Refuse(e)
	}
	if err = d.operations.SyncSnapshot(fd); err != nil {
		return fault.Unknown(err)
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	last, e := d.ReadStopLedger()
	if e != nil || !bytes.Equal(last, expected) {
		return fault.Unknown(e)
	}
	marked, e := d.StopWitness()
	if e != nil || !marked {
		return fault.Unknown(e)
	}
	return nil
}

// BeginStopLedger makes the first write of the ledger and of its witness.
func (d *Disk) BeginStopLedger(raw []byte) error {
	if err := d.begin(StopJournal, raw); err != nil {
		return err
	}
	if err := d.QualifyStopLedger(raw); err != nil {
		return fault.Unknown(err)
	}
	return nil
}

// UpdateStopLedger uses the existing descriptor-relative Store owner and CAS
// digest. Errors after a possible rename are UNKNOWN; same visible bytes are
// never sufficient to infer an original Stop/Settings/cleanup ACK.
func (d *Disk) UpdateStopLedger(raw []byte, expected [32]byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	current, e := d.ReadStopLedger()
	if e != nil || Digest(current) != expected {
		return fault.Refuse(e)
	}
	name, e := descriptor.Name(".computer-stop-prerequisite-", 16, ".tmp")
	if e != nil {
		return fault.Refuse(e)
	}
	fd, e := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return fault.Refuse(e)
	}
	file := os.NewFile(uintptr(fd), name)
	renamed := false
	defer func() {
		if !renamed {
			if removed := unix.Unlinkat(d.dir, name, 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
				err = fault.Unknown(errors.Join(err, removed))
			}
		}
	}()
	n, written := file.Write(raw)
	if written == nil && n != len(raw) {
		written = io.ErrShortWrite
	}
	if written == nil {
		written = file.Sync()
	}
	closed := d.closeFile(file)
	if written != nil || closed != nil {
		return fault.Refuse(written, closed)
	}
	if e = d.check(); e != nil {
		return e
	}
	current, e = d.ReadStopLedger()
	if e != nil || Digest(current) != expected {
		return fault.Refuse(e)
	}
	marked, e := d.StopWitness()
	if e != nil || !marked {
		return fault.Refuse(e)
	}
	if e = unix.Renameat(d.dir, name, d.dir, stopLedgerName); e != nil {
		return fault.Unknown(e)
	}
	renamed = true
	if e = d.operations.SyncDirectory(d.dir); e != nil {
		return fault.Unknown(e)
	}
	if e = d.QualifyStopLedger(raw); e != nil {
		return fault.Unknown(e)
	}
	return nil
}
