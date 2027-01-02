package disk

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// witnessed names a journal that has a permanent witness of its first presence,
// with the content of that witness. prefix begins the private names its writes
// make their files under.
type witnessed struct {
	name    string
	witness string
	payload string
	prefix  string
}

// StopJournal is the Stop ledger with its witness.
var StopJournal = witnessed{stopLedgerName, stopWitnessName, stopWitnessPayload, ".computer-stop-prerequisite-"}

// first is the private name of a journal's first write, which no other write
// uses: it stands only while the journal never had its name.
func (w witnessed) first() string {
	return w.prefix + "first.tmp"
}

// stage writes raw whole and synced under a private name. It takes no name a
// reader knows, so whatever fails here has published nothing.
func (d *Disk) stage(temporary string, raw []byte) error {
	if err := unix.Unlinkat(d.dir, temporary, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	fd, err := unix.Openat(d.dir, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), temporary)
	n, err := file.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, d.closeFile(file)); err != nil {
		return errors.Join(err, unix.Unlinkat(d.dir, temporary, 0))
	}
	return nil
}

// mark publishes the witness whole or not at all, and durably.
func (d *Disk) mark(w witnessed) error {
	temporary, err := descriptor.Name(w.prefix, 16, ".tmp")
	if err != nil {
		return fault.Refuse(err)
	}
	if err = d.stage(temporary, []byte(w.payload)); err != nil {
		return fault.Refuse(err)
	}
	if err = d.operations.PublishMark(d.dir, temporary, w.witness); err != nil {
		removed := unix.Unlinkat(d.dir, temporary, 0)
		// The private name is gone: the rename took effect, whatever it
		// reported, and the witness may stand.
		if errors.Is(removed, unix.ENOENT) {
			return fault.Unknown(err)
		}
		return fault.Refuse(err, removed)
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	return nil
}

// begin makes the first write of a journal that has neither name nor witness, in
// an order that neither a kill nor a full disk leaves refused: the bytes under
// their private name, then the witness, and only then the journal's name. Until
// the witness may have its name, a failure takes the bytes away and leaves a
// journal that was never there. From there on the bytes stay, the only good copy
// of what the witness stands for: after a kill, or a failure that answers
// unknown, the next opening's Finish names them.
func (d *Disk) begin(w witnessed, raw []byte) error {
	if err := d.check(); err != nil {
		return err
	}
	var standing unix.Stat_t
	if err := unix.Fstatat(d.dir, w.name, &standing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return fault.Refuse(unix.EEXIST, err)
	}
	if err := d.stage(w.first(), raw); err != nil {
		return fault.Refuse(err)
	}
	// A witness that already has its name refuses here.
	if err := d.mark(w); err != nil {
		if fault.OutcomeUnknown(err) {
			return err
		}
		if removed := unix.Unlinkat(d.dir, w.first(), 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
			return fault.Unknown(errors.Join(err, removed))
		}
		return err
	}
	if err := descriptor.RenameNew(d.dir, w.first(), w.name); err != nil {
		return fault.Unknown(err)
	}
	if err := d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	return nil
}

// Finish names the bytes of a first write that was stopped between its witness
// and its journal's name. They were synced before the witness was made and are
// under the name only that write uses. holds says they are a whole first journal
// of this store; whatever else is there is left, and the journal stays missing.
func (d *Disk) Finish(w witnessed, maximum int64, holds func([]byte) bool) (err error) {
	fd, err := unix.Openat(d.dir, w.first(), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fault.Refuse(err)
	}
	file := os.NewFile(uintptr(fd), w.first())
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = fault.Refuse(err, closed)
		}
	}()
	info, err := descriptor.Stat(fd)
	if err != nil || !private(info, unix.S_IFREG, 0600) || info.Nlink != 1 || info.Size < 1 || maximum > 0 && info.Size > maximum {
		return fault.Refuse(err)
	}
	raw, err := limit.Read(file, info.Size)
	if err != nil || !holds(raw) {
		return fault.Refuse(err)
	}
	if err = descriptor.RenameNew(d.dir, w.first(), w.name); err != nil {
		return fault.Refuse(err)
	}
	if err = d.operations.SyncDirectory(d.dir); err != nil {
		return fault.Unknown(err)
	}
	return d.check()
}
