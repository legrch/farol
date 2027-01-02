package access

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// This record family shares the existing access Store's lifetime flock and
// mutex. Its independent first-presence witness never changes the C4 lock byte.
const stopLedgerName = "computer-stop-prerequisite.json"
const stopWitnessName = "computer-stop-prerequisite.present"
const stopWitnessPayload = "P\n"
const stopLedgerMaxBytes = 128 * 1024

type stopLedgerRow struct {
	Schema     int            `json:"schema"`
	ProfileID  string         `json:"profileId"`
	OwnerID    string         `json:"ownerId"`
	ComputerID string         `json:"computerId"`
	Entries    []stopEntryRow `json:"entries"`
}

type stopRequestRow struct {
	OperationID         string `json:"operationId"`
	RequestDigest       string `json:"requestDigest"`
	CommandKind         string `json:"commandKind"`
	CommandDigest       string `json:"commandDigest"`
	Purpose             string `json:"purpose"`
	ProfileID           string `json:"profileId"`
	OwnerID             string `json:"ownerId"`
	ComputerID          string `json:"computerId"`
	WorkspaceID         string `json:"workspaceId"`
	Root                string `json:"root"`
	ConsentDigest       string `json:"consentDigest"`
	ExpectedRevision    string `json:"expectedRevision"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	SettingsDigest      string `json:"settingsDigest"`
	BootUUID            string `json:"bootUuid"`
	HostLifetimeID      string `json:"hostLifetimeId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	BuildID             string `json:"buildId"`
	StopEffectID        string `json:"stopEffectId"`
	SettingsEffectID    string `json:"settingsEffectId"`
	CleanupEffectID     string `json:"cleanupEffectId"`
	ChildOperationID    string `json:"childOperationId,omitempty"`
	ChildMode           string `json:"childMode,omitempty"`
	ChildIntentDigest   string `json:"childIntentDigest,omitempty"`
}

type stopClosureRow struct {
	EffectID            string `json:"effectId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	LifecycleID         string `json:"lifecycleId"`
	StopRevision        string `json:"stopRevision"`
	PreparationRevision string `json:"preparationRevision"`
	ClosureOperationID  string `json:"closureOperationId"`
	ClosureDigest       string `json:"closureDigest"`
}

type stopSettingsPlanRow struct {
	EffectID            string `json:"effectId"`
	ExpectedRevision    string `json:"expectedRevision"`
	ExpectedDigest      string `json:"expectedDigest"`
	NextRevision        string `json:"nextRevision"`
	NextDigest          string `json:"nextDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type stopSettingsReceiptRow struct {
	EffectID            string `json:"effectId"`
	Revision            string `json:"revision"`
	DocumentDigest      string `json:"documentDigest"`
	ComputerGeneration  string `json:"computerGeneration"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ConsentDigest       string `json:"consentDigest"`
}

type stopCleanupReceiptRow struct {
	EffectID          string `json:"effectId"`
	BackendGeneration string `json:"backendGeneration"`
	RuntimeID         string `json:"runtimeId"`
	Digest            string `json:"digest"`
}

type stopEntryRow struct {
	Request        stopRequestRow          `json:"request"`
	Phase          journal.StopPhase       `json:"phase"`
	Closure        *stopClosureRow         `json:"closure,omitempty"`
	SettingsIntent *stopSettingsPlanRow    `json:"settingsIntent,omitempty"`
	SettingsAck    *stopSettingsReceiptRow `json:"settingsAck,omitempty"`
	CleanupAck     *stopCleanupReceiptRow  `json:"cleanupAck,omitempty"`
	Refusal        string                  `json:"refusal,omitempty"`
	UnresolvedAt   journal.StopPhase       `json:"unresolvedAt,omitempty"`
	Uncertainty    string                  `json:"uncertainty,omitempty"`
}

func storedStopEntry(e journal.StopEntry) stopEntryRow {
	return stopEntryRow{
		Request:        stopRequestRow(e.Request),
		Phase:          e.Phase,
		Closure:        (*stopClosureRow)(e.Closure),
		SettingsIntent: (*stopSettingsPlanRow)(e.SettingsIntent),
		SettingsAck:    (*stopSettingsReceiptRow)(e.SettingsAck),
		CleanupAck:     (*stopCleanupReceiptRow)(e.CleanupAck),
		Refusal:        e.Refusal,
		UnresolvedAt:   e.UnresolvedAt,
		Uncertainty:    e.Uncertainty,
	}
}

func (r stopEntryRow) domain() journal.StopEntry {
	return journal.StopEntry{
		Request:        journal.StopRequest(r.Request),
		Phase:          r.Phase,
		Closure:        (*journal.StopClosure)(r.Closure),
		SettingsIntent: (*journal.StopSettingsPlan)(r.SettingsIntent),
		SettingsAck:    (*journal.StopSettingsReceipt)(r.SettingsAck),
		CleanupAck:     (*journal.StopCleanupReceipt)(r.CleanupAck),
		Refusal:        r.Refusal,
		UnresolvedAt:   r.UnresolvedAt,
		Uncertainty:    r.Uncertainty,
	}
}

func stopEntryRows(entries []journal.StopEntry) []stopEntryRow {
	if entries == nil {
		return nil
	}
	out := make([]stopEntryRow, len(entries))
	for i, e := range entries {
		out[i] = storedStopEntry(e)
	}
	return out
}

func stopEntries(entries []stopEntryRow) []journal.StopEntry {
	if entries == nil {
		return nil
	}
	out := make([]journal.StopEntry, len(entries))
	for i, e := range entries {
		out[i] = e.domain()
	}
	return out
}

func encodeStopLedger(b Binding, value journal.StopLedger) ([]byte, error) {
	if !value.Valid() {
		return nil, unavailable()
	}
	raw, err := json.Marshal(stopLedgerRow{
		Schema:     1,
		ProfileID:  b.ProfileID,
		OwnerID:    b.OwnerID,
		ComputerID: b.ComputerID,
		Entries:    stopEntryRows(value.Entries),
	})
	if err != nil || len(raw)+1 > stopLedgerMaxBytes {
		return nil, refuse(err)
	}
	return append(raw, '\n'), nil
}

// Reserve the serialized union of all possible later fields, including UNKNOWN
// and refusal metadata. This is sizing only, never a receipt or valid history.
// Fixed request fields retain their actual JSON escaping; future identifiers,
// digests and decimal counters have the closed syntax/limits in StopEntry.Valid.
func stopCompletionCapacity(raw []byte, entry journal.StopEntry) bool {
	admission, err := json.Marshal(storedStopEntry(entry))
	if err != nil {
		return false
	}
	r := entry.Request
	decimal := strings.Repeat("9", 20)
	digest := strings.Repeat("a", 64)
	uuid := "11111111-1111-4111-8111-111111111111"
	entry.Phase = journal.StopComplete
	entry.Closure = &journal.StopClosure{
		EffectID:            r.StopEffectID,
		BackendGeneration:   r.BackendGeneration,
		RuntimeID:           r.RuntimeID,
		LifecycleID:         uuid,
		StopRevision:        decimal,
		PreparationRevision: decimal,
		ClosureOperationID:  uuid,
		ClosureDigest:       digest,
	}
	entry.SettingsIntent = &journal.StopSettingsPlan{
		EffectID:            r.SettingsEffectID,
		ExpectedRevision:    r.ExpectedRevision,
		ExpectedDigest:      r.SettingsDigest,
		NextRevision:        decimal,
		NextDigest:          digest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	entry.SettingsAck = &journal.StopSettingsReceipt{
		EffectID:            r.SettingsEffectID,
		Revision:            decimal,
		DocumentDigest:      digest,
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	entry.CleanupAck = &journal.StopCleanupReceipt{
		EffectID:          r.CleanupEffectID,
		BackendGeneration: r.BackendGeneration,
		RuntimeID:         r.RuntimeID,
		Digest:            digest,
	}
	entry.Refusal = "cancelled_before_dispatch"
	entry.UnresolvedAt = journal.StopAdmissionIntent
	entry.Uncertainty = "settings_unconfirmed"
	maximum, err := json.Marshal(storedStopEntry(entry))
	return err == nil && len(raw)-len(admission)+len(maximum) <= stopLedgerMaxBytes
}

func decodeStopLedger(b Binding, raw []byte) (journal.StopLedger, error) {
	empty := journal.StopLedger{}
	if len(raw) == 0 || len(raw) > stopLedgerMaxBytes {
		return empty, unavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var doc stopLedgerRow
	if decoder.Decode(&doc) != nil || doc.Schema != 1 ||
		doc.ProfileID != b.ProfileID || doc.OwnerID != b.OwnerID ||
		doc.ComputerID != b.ComputerID {
		return empty, unavailable()
	}
	value := journal.StopLedger{Entries: stopEntries(doc.Entries)}
	// Byte-for-byte canonical equality rejects duplicated keys, excess data,
	// alternate encodings, and keys absent from the closed current schema.
	expected, err := encodeStopLedger(b, value)
	if err != nil || !bytes.Equal(expected, raw) {
		return empty, unavailable()
	}
	return value, nil
}

// stopWitness is a separate protected, permanently retained first-presence
// observation. A malformed marker is never interpreted as an absent marker.
func (d *disk) stopWitness() (present bool, err error) {
	if err = d.check(); err != nil {
		return false, err
	}
	fd, e := unix.Openat(d.dir, stopWitnessName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return false, nil
	}
	if e != nil {
		return false, refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopWitnessName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			present, err = false, refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(stopWitnessPayload)) {
		return false, refuse(e)
	}
	raw, e := limit.Read(file, int64(len(stopWitnessPayload)))
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || string(raw) != stopWitnessPayload || !descriptor.Stable(before, after) {
		return false, refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopWitnessName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return false, refuse(e)
	}
	if e = d.check(); e != nil {
		return false, e
	}
	return true, nil
}

func (d *disk) readStopLedger() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, e := unix.Openat(d.dir, stopLedgerName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if e != nil {
		return nil, refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopLedgerName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			raw, err = nil, refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) ||
		before.Size < 1 || before.Size > stopLedgerMaxBytes {
		return nil, refuse(e)
	}
	raw, e = limit.Read(file, stopLedgerMaxBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || len(raw) == 0 ||
		!descriptor.Stable(before, after) {
		return nil, refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopLedgerName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, refuse(e)
	}
	if e = d.check(); e != nil {
		return nil, e
	}
	return raw, nil
}

// qualifyStopLedger observes CURRENT durability after restart without changing
// an original effect, reconstructing caller delivery or completing a phase.
func (d *disk) qualifyStopLedger(expected []byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	fd, e := unix.Openat(d.dir, stopLedgerName, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return refuse(e)
	}
	file := os.NewFile(uintptr(fd), stopLedgerName)
	defer func() {
		if closed := d.closeFile(file); closed != nil {
			err = refuse(err, closed)
		}
	}()
	before, e := descriptor.Stat(fd)
	if e != nil || !private(before, unix.S_IFREG, 0600) || before.Size != int64(len(expected)) {
		return refuse(e)
	}
	actual, e := limit.Read(file, stopLedgerMaxBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	if e != nil || statErr != nil || !bytes.Equal(actual, expected) || !descriptor.Stable(before, after) {
		return refuse(e, statErr)
	}
	if e = unix.Fstatat(d.dir, stopLedgerName, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil ||
		!descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return refuse(e)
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
	last, e := d.readStopLedger()
	if e != nil || !bytes.Equal(last, expected) {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	marked, e := d.stopWitness()
	if e != nil || !marked {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	return nil
}

// beginStopLedger makes the first write of the ledger and of its witness.
func (d *disk) beginStopLedger(raw []byte) error {
	if err := d.begin(stopJournal, raw); err != nil {
		return err
	}
	if err := d.qualifyStopLedger(raw); err != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   err,
		}
	}
	return nil
}

// updateStopLedger uses the existing descriptor-relative Store owner and CAS
// digest. Errors after a possible rename are UNKNOWN; same visible bytes are
// never sufficient to infer an original Stop/Settings/cleanup ACK.
func (d *disk) updateStopLedger(raw []byte, expected [32]byte) (err error) {
	if err = d.check(); err != nil {
		return err
	}
	current, e := d.readStopLedger()
	if e != nil || digest(current) != expected {
		return refuse(e)
	}
	name, e := descriptor.Name(".computer-stop-prerequisite-", 16, ".tmp")
	if e != nil {
		return refuse(e)
	}
	fd, e := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return refuse(e)
	}
	file := os.NewFile(uintptr(fd), name)
	renamed := false
	defer func() {
		if !renamed {
			if removed := unix.Unlinkat(d.dir, name, 0); removed != nil && !errors.Is(removed, unix.ENOENT) {
				err = &CommitFailure{
					Unknown: true,
					cause:   errors.Join(err, removed),
				}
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
		return refuse(written, closed)
	}
	if e = d.check(); e != nil {
		return e
	}
	current, e = d.readStopLedger()
	if e != nil || digest(current) != expected {
		return refuse(e)
	}
	marked, e := d.stopWitness()
	if e != nil || !marked {
		return refuse(e)
	}
	if e = unix.Renameat(d.dir, name, d.dir, stopLedgerName); e != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	renamed = true
	if e = d.syncDirectory(d.dir); e != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	if e = d.qualifyStopLedger(raw); e != nil {
		return &CommitFailure{
			Unknown: true,
			cause:   e,
		}
	}
	return nil
}
