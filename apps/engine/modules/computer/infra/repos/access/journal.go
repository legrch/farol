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

type journalRow struct {
	Schema     int        `json:"schema"`
	ProfileID  string     `json:"profileId"`
	OwnerID    string     `json:"ownerId"`
	ComputerID string     `json:"computerId"`
	Entries    []entryRow `json:"entries"`
}

type requestRow struct {
	OperationID        string `json:"operationId"`
	RequestDigest      string `json:"requestDigest"`
	ConsentDigest      string `json:"consentDigest"`
	ProfileID          string `json:"profileId"`
	OwnerID            string `json:"ownerId"`
	ComputerID         string `json:"computerId"`
	WorkspaceID        string `json:"workspaceId"`
	Root               string `json:"root"`
	ExpectedRevision   string `json:"expectedRevision"`
	ExpectedGeneration string `json:"expectedGeneration"`
	BootUUID           string `json:"bootUuid"`
	HostLifetimeID     string `json:"hostLifetimeId"`
	RecoveryParent     string `json:"recoveryParent,omitempty"`
}

type receiptRow struct {
	EffectID string `json:"effectId"`
	Digest   string `json:"digest"`
}

type certificateRow struct {
	Kind          journal.Phase `json:"kind"`
	RequestDigest string        `json:"requestDigest"`
	ConsentDigest string        `json:"consentDigest"`
	Settings      receiptRow    `json:"settings"`
	Publication   receiptRow    `json:"publication"`
	Cleanup       receiptRow    `json:"cleanup"`
}

type admissionLinkRow struct {
	ParentOperationID  string `json:"parentOperationId"`
	CertificateDigest  string `json:"certificateDigest"`
	Mode               string `json:"mode"`
	ChildIntentDigest  string `json:"childIntentDigest"`
	FullRequestDigest  string `json:"fullRequestDigest"`
	SettingsRevision   string `json:"settingsRevision"`
	SettingsGeneration string `json:"settingsGeneration"`
	SettingsDigest     string `json:"settingsDigest"`
}

type entryRow struct {
	Request        requestRow        `json:"request"`
	Parent         *admissionLinkRow `json:"parent,omitempty"`
	Phase          journal.Phase     `json:"phase"`
	Native         receiptRow        `json:"native,omitempty"`
	Withdraw       receiptRow        `json:"withdrawIntent,omitempty"`
	WithdrawAck    receiptRow        `json:"withdrawAck,omitempty"`
	Settings       receiptRow        `json:"settingsIntent,omitempty"`
	SettingsAck    receiptRow        `json:"settingsAck,omitempty"`
	Publication    receiptRow        `json:"publishIntent,omitempty"`
	PublicationAck receiptRow        `json:"publishAck,omitempty"`
	Cleanup        receiptRow        `json:"closeIntent,omitempty"`
	CleanupAck     receiptRow        `json:"closeAck,omitempty"`
	Certificate    *certificateRow   `json:"certificate,omitempty"`
	DischargedBy   string            `json:"dischargedBy,omitempty"`
}

func storedCertificate(c *journal.Certificate) *certificateRow {
	if c == nil {
		return nil
	}
	return &certificateRow{
		Kind:          c.Kind,
		RequestDigest: c.RequestDigest,
		ConsentDigest: c.ConsentDigest,
		Settings:      receiptRow(c.Settings),
		Publication:   receiptRow(c.Publication),
		Cleanup:       receiptRow(c.Cleanup),
	}
}

func (r *certificateRow) domain() *journal.Certificate {
	if r == nil {
		return nil
	}
	return &journal.Certificate{
		Kind:          r.Kind,
		RequestDigest: r.RequestDigest,
		ConsentDigest: r.ConsentDigest,
		Settings:      journal.Receipt(r.Settings),
		Publication:   journal.Receipt(r.Publication),
		Cleanup:       journal.Receipt(r.Cleanup),
	}
}

func storedEntry(e journal.Entry) entryRow {
	return entryRow{
		Request:        requestRow(e.Request),
		Parent:         (*admissionLinkRow)(e.Parent),
		Phase:          e.Phase,
		Native:         receiptRow(e.Native),
		Withdraw:       receiptRow(e.Withdraw),
		WithdrawAck:    receiptRow(e.WithdrawAck),
		Settings:       receiptRow(e.Settings),
		SettingsAck:    receiptRow(e.SettingsAck),
		Publication:    receiptRow(e.Publication),
		PublicationAck: receiptRow(e.PublicationAck),
		Cleanup:        receiptRow(e.Cleanup),
		CleanupAck:     receiptRow(e.CleanupAck),
		Certificate:    storedCertificate(e.Certificate),
		DischargedBy:   e.DischargedBy,
	}
}

func (r entryRow) domain() journal.Entry {
	return journal.Entry{
		Request:        journal.Request(r.Request),
		Parent:         (*journal.AdmissionLink)(r.Parent),
		Phase:          r.Phase,
		Native:         journal.Receipt(r.Native),
		Withdraw:       journal.Receipt(r.Withdraw),
		WithdrawAck:    journal.Receipt(r.WithdrawAck),
		Settings:       journal.Receipt(r.Settings),
		SettingsAck:    journal.Receipt(r.SettingsAck),
		Publication:    journal.Receipt(r.Publication),
		PublicationAck: journal.Receipt(r.PublicationAck),
		Cleanup:        journal.Receipt(r.Cleanup),
		CleanupAck:     journal.Receipt(r.CleanupAck),
		Certificate:    r.Certificate.domain(),
		DischargedBy:   r.DischargedBy,
	}
}

func entryRows(entries []journal.Entry) []entryRow {
	if entries == nil {
		return nil
	}
	out := make([]entryRow, len(entries))
	for i, e := range entries {
		out[i] = storedEntry(e)
	}
	return out
}

func journalEntries(entries []entryRow) []journal.Entry {
	if entries == nil {
		return nil
	}
	out := make([]journal.Entry, len(entries))
	for i, e := range entries {
		out[i] = e.domain()
	}
	return out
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
	raw, err := json.Marshal(journalRow{
		Schema:     journalSchema(value),
		ProfileID:  binding.ProfileID,
		OwnerID:    binding.OwnerID,
		ComputerID: binding.ComputerID,
		Entries:    entryRows(value.Entries),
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
	var doc journalRow
	if decoder.Decode(&doc) != nil || (doc.Schema != 1 && doc.Schema != 2) || doc.ProfileID != binding.ProfileID || doc.OwnerID != binding.OwnerID || doc.ComputerID != binding.ComputerID {
		return out, unavailable()
	}
	// Own publication always uses a unique canonical JSON encoding. This also
	// rejects duplicate fields, alternative numeric spellings and trailing data.
	out = journal.Journal{Entries: journalEntries(doc.Entries)}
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
