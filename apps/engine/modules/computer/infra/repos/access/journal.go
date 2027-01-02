package access

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// Private, descriptor-relative WAL under the existing access lifetime lock.
// The lock file also contains a one-byte existence witness: loss of the WAL
// after one confirmed intent never silently restores a legacy empty journal.
const transitionName = "computer-transition.json"
const transitionMaxBytes = 256 * 1024
const journalMarker = "J"

type journalDocument struct {
	Schema     int             `json:"schema"`
	ProfileID  string          `json:"profileId"`
	OwnerID    string          `json:"ownerId"`
	ComputerID string          `json:"computerId"`
	Entries    []journal.Entry `json:"entries"`
}

// Schema-1 remains byte-for-byte canonical for historical entries. A linked
// child upgraded the entire document to schema-2 in its SINGLE C4 WAL append;
// earlier entries retain their original absent link fields.
func journalSchema(value journal.Journal) int {
	for _, entry := range value.Entries {
		if entry.Parent != nil {
			return 2
		}
	}
	return 1
}

func encodeJournal(binding Binding, value journal.Journal) ([]byte, error) {
	if !value.Valid() {
		return nil, unavailable()
	}
	raw, err := json.Marshal(journalDocument{
		Schema:     journalSchema(value),
		ProfileID:  binding.ProfileID,
		OwnerID:    binding.OwnerID,
		ComputerID: binding.ComputerID,
		Entries:    value.Entries,
	})
	if err != nil || len(raw)+1 > transitionMaxBytes {
		return nil, refuse(err)
	}
	return append(raw, '\n'), nil
}
func decodeJournal(binding Binding, raw []byte) (journal.Journal, error) {
	out := journal.Journal{}
	if len(raw) == 0 || len(raw) > transitionMaxBytes {
		return out, unavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var doc journalDocument
	if decoder.Decode(&doc) != nil || (doc.Schema != 1 && doc.Schema != 2) || doc.ProfileID != binding.ProfileID || doc.OwnerID != binding.OwnerID || doc.ComputerID != binding.ComputerID {
		return out, unavailable()
	}
	// Own publication always uses a unique canonical JSON encoding. This also
	// rejects duplicate fields, alternative numeric spellings and trailing data.
	out = journal.Journal{Entries: doc.Entries}
	// A prior schema-1 reader may never invent a parent certificate, while a
	// schema-2 reader must not accept a silently downgraded/unlinked document.
	if doc.Schema != journalSchema(out) {
		return journal.Journal{}, unavailable()
	}
	expected, err := encodeJournal(binding, out)
	if err != nil || !bytes.Equal(expected, raw) {
		return journal.Journal{}, unavailable()
	}
	return out, nil
}

func (d *disk) journalMarked() (bool, error) {
	if err := d.check(); err != nil {
		return false, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(d.lock, &info); err != nil || info.Size < 0 || info.Size > 1 {
		return false, refuse(err)
	}
	if info.Size == 0 {
		return false, nil
	}
	var b [1]byte
	if n, e := unix.Pread(d.lock, b[:], 0); e != nil || n != 1 || string(b[:]) != journalMarker {
		return false, refuse(e)
	}
	return true, nil
}
func (d *disk) markJournal() error {
	current, err := d.journalMarked()
	if err != nil {
		return err
	}
	if current {
		return nil
	}
	if n, e := unix.Pwrite(d.lock, []byte(journalMarker), 0); e != nil || n != 1 {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	if e := unix.Fsync(d.lock); e != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	ok, e := d.journalMarked()
	if e != nil || !ok {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	return nil
}

func (d *disk) readJournal() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, e := unix.Openat(d.dir, transitionName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if e != nil {
		return nil, refuse(e)
	}
	f := os.NewFile(uintptr(fd), transitionName)
	defer func() {
		if closed := d.closeFile(f); closed != nil {
			raw, err = nil, refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size < 1 || before.Size > transitionMaxBytes {
		return nil, refuse(e)
	}
	raw, e = limit.Read(f, transitionMaxBytes)
	if e != nil {
		return nil, refuse(e)
	}
	after, e := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || !descriptor.Stable(before, after) {
		return nil, refuse(e)
	}
	if e = unix.Fstatat(d.dir, transitionName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil || !descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, refuse(e)
	}
	if e = d.check(); e != nil {
		return nil, e
	}
	return raw, nil
}

// qualifyJournal is restart-current fsync, directory fsync, exact readback;
// no logical effect, prior caller acknowledgement or grant is replayed.
func (d *disk) qualifyJournal(raw []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, e := unix.Openat(d.dir, transitionName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return refuse(e)
	}
	f := os.NewFile(uintptr(fd), transitionName)
	defer func() {
		if closeErr := d.closeFile(f); closeErr != nil {
			err = refuse(err, closeErr)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(raw)) {
		return refuse(e)
	}
	bytesRead, e := limit.Read(f, transitionMaxBytes)
	after, statErr := descriptor.Stat(fd)
	if e != nil || statErr != nil || !bytes.Equal(bytesRead, raw) || !descriptor.Stable(before, after) {
		return refuse(e, statErr)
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
	last, e := d.readJournal()
	if e != nil || !bytes.Equal(last, raw) {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	return nil
}
