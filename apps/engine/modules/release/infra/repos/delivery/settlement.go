//go:build darwin || linux

package delivery

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settlement"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/trace"
)

const (
	receiptFile = "last-update.json"
	restoreFile = "restore-pending.json"
	journalFile = "journal.json"
	exitFile    = "restore-exit.json"
	archiveFile = "settled-receipt.json"

	readySchema   = "farol.ready-update/1"
	refusalSchema = "farol.update-refusal/1"
	journalSchema = "farol.installed-update-journal/1"

	instantForm = "2006-01-02T15:04:05.000Z"
)

var (
	_ repo.SettlementRecords = (*Repo)(nil)

	controls = regexp.MustCompile("[\x00-\x1f\x7f]")
)

func operationOf(op codec.Operation) release.Operation {
	return release.Operation{ID: op.ID, Source: release.Build(op.Source), Target: release.Build(op.Target)}
}

func recordOf(op release.Operation) codec.Operation {
	return codec.Operation{ID: op.ID, Source: codec.Build(op.Source), Target: codec.Build(op.Target)}
}

func optional[A, B any](value *A, as func(A) B) *B {
	if value == nil {
		return nil
	}
	is := as(*value)
	return &is
}

func helperOf(h codec.Helper) release.Helper {
	is := release.Helper{PID: h.PID}
	if h.ProcessStart != nil {
		is.ProcessStart = *h.ProcessStart
	}
	return is
}

func keptOf(r codec.Retained) settlement.Kept {
	return settlement.Kept{
		Handle: r.Handle, Manifest: r.Manifest, Notes: r.Notes, ID: r.DownloadID, Released: r.ArchiveReleased,
		Operation: optional(r.Operation, operationOf), Preparation: optional(r.Preparation, operationOf),
		Named: r.HelperPresent, Helper: optional(r.Helper, helperOf),
	}
}

// find reads a record. One that is no record at all is a failure with a code; none
// is nil without an error.
func (r *Repo) find(root, name string) ([]byte, time.Time, error) {
	data, written, err := r.read(root, name)
	if errors.Is(err, codec.Invalid) || err == nil && data != nil && codec.Damaged(data) {
		return nil, time.Time{}, delivery.Uncertain(settlement.RecordInvalid)
	}
	return data, written, err
}

// Ready reads the update that waits for the owner.
func (r *Repo) Ready(root string) (*settlement.Kept, int64, error) {
	data, written, err := r.find(root, readyFile)
	if err != nil || data == nil {
		return nil, 0, err
	}
	record, err := codec.DecodeRetained(data)
	if err != nil {
		return nil, 0, err
	}
	kept := keptOf(*record)
	return &kept, written.UnixMilli(), nil
}

// Receipt reads that of the last settled update.
func (r *Repo) Receipt(root string) (*settlement.Receipt, []byte, error) {
	data, _, err := r.find(root, receiptFile)
	if err != nil || data == nil {
		return nil, nil, err
	}
	record, err := codec.DecodeReceipt(data)
	if err != nil {
		return nil, nil, err
	}
	return &settlement.Receipt{Kept: keptOf(record.Retained), Phase: record.Phase, Running: record.RunningBuildID}, data, nil
}

// Restore reads a way back. It is a fence, so one of any other form is damaged.
func (r *Repo) Restore(root string) (*settlement.Restore, error) {
	data, _, err := r.find(root, restoreFile)
	if err != nil || data == nil {
		return nil, err
	}
	record, err := codec.DecodeRestore(data)
	if err != nil {
		return nil, delivery.Uncertain(settlement.RecordInvalid)
	}
	build := func(b codec.Build) release.Build { return release.Build(b) }
	return &settlement.Restore{
		Action: record.Action, Operation: operationOf(record.Operation), Prior: record.PriorPhase,
		NotStartedAt: optional(record.NotStartedAt, build), InstalledBefore: optional(record.InstalledBefore, build),
		Named: record.HelperPresent, Helper: optional(record.Helper, helperOf),
	}, nil
}

// Marker reads the record that a package may still be unpacked.
func (r *Repo) Marker(root string) (*settlement.Marker, error) {
	data, _, err := r.find(root, fenceFile)
	if err != nil || data == nil {
		return nil, err
	}
	value, _ := document.Decode(data)
	object, _ := value.(map[string]any)
	handle, named := object["handle"].(string)
	operation, copied := object["operationRoot"].(string)
	if controls.MatchString(handle) || controls.MatchString(operation) {
		return nil, delivery.Uncertain(settlement.RecordInvalid)
	}
	keys := []string{"schema", "handle"}
	if _, has := object["operationRoot"]; has {
		keys = append(keys, "operationRoot")
		named = named && copied && check.Fits(operation, 1, 4096)
	}
	return &settlement.Marker{
		Raw: data, Handle: handle, OperationRoot: operation,
		Formed: named && check.Fits(handle, 1, 4096) && document.Exactly(object, keys) && object["schema"] == "farol.update-package-cleanup/1",
	}, nil
}

// Journal reads that of a helper. A helper at work replaces it, which may fall into
// the reading, so a damaged one is read again.
func (r *Repo) Journal(root string, op release.Operation) (*release.Journal, error) {
	at := filepath.Join(root, op.ID)
	data, _, err := r.find(at, journalFile)
	var damaged *delivery.Failure
	if errors.As(err, &damaged) {
		data, _, err = r.find(at, journalFile)
	}
	if errors.As(err, &damaged) {
		return nil, delivery.Uncertain(settlement.JournalInvalid)
	} else if err != nil || data == nil {
		return nil, err
	}
	record, err := codec.ReadJournal(data)
	if err != nil {
		return nil, delivery.Uncertain(settlement.JournalInvalid)
	}
	if operationOf(record.Operation) != op {
		return nil, codec.BindingMismatch
	}
	journal := record.Domain()
	return &journal, nil
}

// Bound compares the whole binding.
func (r *Repo) Bound(root string, op release.Operation, shared bool) bool {
	want, ok := slot.Bytes(op, shared)
	data, _, err := r.read(filepath.Join(root, op.ID), settlement.Binding)
	return ok && err == nil && bytes.Equal(data, want)
}

// Entries lists the folder of an operation.
func (r *Repo) Entries(root string, op release.Operation) ([]string, error) {
	directory, err := stage.Private(filepath.Join(root, op.ID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	return directory.Readdirnames(-1)
}

// field is one name of a record. The order of the names is that in which the
// desktop has always written them, which depends on what it had read.
type field struct {
	name  string
	value any
}

type fields []field

// MarshalJSON writes them in their order.
func (f fields) MarshalJSON() ([]byte, error) {
	out := []byte{'{'}
	for index, one := range f {
		if index > 0 {
			out = append(out, ',')
		}
		value, err := encode(one.value)
		if err != nil {
			return nil, err
		}
		out = append(append(append(out, '"'), one.name...), '"', ':')
		out = append(out, bytes.TrimSuffix(value, []byte{'\n'})...)
	}
	return append(out, '}'), nil
}

func helperRecord(helper *release.Helper) any {
	if helper == nil {
		return nil
	}
	record := struct {
		PID   int64   `json:"pid"`
		Start *string `json:"processStart"`
	}{PID: helper.PID}
	if helper.ProcessStart != "" {
		record.Start = &helper.ProcessStart
	}
	return record
}

func keptFields(kept settlement.Kept) fields {
	out := fields{{"schema", readySchema}, {"handle", kept.Handle}, {"manifest", json.RawMessage(kept.Manifest)}}
	if kept.Notes != nil {
		out = append(out, field{"notes", *kept.Notes})
	}
	out = append(out, field{"operation", optional(kept.Operation, recordOf)})
	if kept.ID != "" {
		out = append(out, field{"downloadId", kept.ID})
	}
	if kept.Released != nil {
		out = append(out, field{"archiveReleased", kept.ArchiveGone()})
	}
	if kept.Named {
		out = append(out, field{"helper", helperRecord(kept.Helper)})
	}
	if kept.Released == nil && kept.GivenUp {
		out = append(out, field{"archiveReleased", true})
	}
	if kept.Preparation != nil {
		out = append(out, field{"preparation", recordOf(*kept.Preparation)})
	}
	return out
}

// keep writes a record that a reader of these records takes back.
func (r *Repo) keep(root, name string, value any, read func([]byte) error) error {
	data, err := encode(value)
	if err == nil {
		err = read(data)
	}
	if err != nil {
		return err
	}
	return r.write(root, name, data)
}

// Keep writes the update that waits for the owner.
func (r *Repo) Keep(root string, kept settlement.Kept) error {
	return r.keep(root, readyFile, keptFields(kept), func(data []byte) error {
		_, err := codec.DecodeRetained(data)
		return err
	})
}

// KeepReceipt writes that of a settled update over the last one.
func (r *Repo) KeepReceipt(root string, receipt settlement.Receipt, at int64) error {
	record := append(keptFields(receipt.Kept),
		field{"observedAt", time.UnixMilli(at).UTC().Format(instantForm)}, field{"phase", receipt.Phase}, field{"runningBuildId", receipt.Running})
	return r.keep(root, receiptFile, record, func(data []byte) error {
		_, err := codec.DecodeReceipt(data)
		return err
	})
}

func nothing([]byte) error { return nil }

// KeepRefusal says beside the folder of an operation that its helper did nothing.
func (r *Repo) KeepRefusal(root string, op release.Operation, code string) error {
	return r.keep(root, op.ID+"-refusal.json", fields{
		{"schema", refusalSchema}, {"action", "apply"}, {"operation", recordOf(op)}, {"code", code},
	}, nothing)
}

// KeepExit says in it that the helper of a way back changed nothing.
func (r *Repo) KeepExit(root string, restore settlement.Restore) error {
	record := fields{{"schema", refusalSchema}, {"action", restore.Action}, {"operation", recordOf(restore.Operation)}}
	if restore.Named {
		record = append(record, field{"helper", helperRecord(restore.Helper)})
	}
	record = append(record, field{"priorPhase", restore.Prior}, field{"installedBefore", optional(restore.InstalledBefore, func(b release.Build) codec.Build { return codec.Build(b) })},
		field{"code", "helper_exited_without_journal_change"})
	return r.keep(filepath.Join(root, restore.Operation.ID), exitFile, record, nothing)
}

// KeepJournal writes how an operation ended.
func (r *Repo) KeepJournal(root string, read *release.Journal, op release.Operation, phase string) error {
	is := recordOf(op)
	schema := field{"schema", journalSchema}
	record := fields{{"operationId", is.ID}, {"source", is.Source}, {"target", is.Target}}
	if read == nil {
		record = slices.Insert(record, 0, schema)
	} else {
		record = append(record, schema)
	}
	return r.keep(filepath.Join(root, op.ID), journalFile, append(record, field{"phase", phase}), func(data []byte) error {
		_, err := codec.DecodeJournal(data, is)
		return err
	})
}

// Archive never writes over what is there: that is either these very bytes or
// something else, which stays.
func (r *Repo) Archive(root string, op release.Operation, raw []byte) error {
	directory, err := stage.Private(filepath.Join(root, op.ID))
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	at := int(directory.Fd())
	if r.absentIn(at, archiveFile) {
		temporary := ".settled-receipt-" + r.ID()[:24]
		trace.Step("write " + archiveFile)
		file, err := r.system.create(at, temporary)
		if err != nil {
			return err
		}
		if err = durable.Write(file, raw, func() error { return r.system.sync(file) }); err == nil {
			trace.Step("link " + archiveFile)
			if err = unix.Linkat(at, temporary, at, archiveFile, 0); errors.Is(err, unix.EEXIST) {
				err = nil
			}
		}
		if err = errors.Join(err, r.system.unlink(at, temporary, 0)); err != nil {
			return err
		}
	}
	if there, _, err := Read(at, archiveFile); err != nil || !bytes.Equal(there, raw) {
		return errors.Join(errChanged, err)
	}
	return r.system.sync(directory)
}

// DropCopy removes the copy through the folder that has it.
func (r *Repo) DropCopy(root string, op release.Operation) error {
	path := filepath.Join(root, op.ID)
	directory, err := stage.Private(path)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	held, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	trace.Step("rm " + settlement.Copy)
	return held.RemoveAll(settlement.Copy)
}

// DropReady removes the update that waited for the owner.
func (r *Repo) DropReady(root string) error { return r.remove(root, readyFile) }

// DropRestore removes a way back.
func (r *Repo) DropRestore(root string) error { return r.remove(root, restoreFile) }

// DropMarker reads the marker again, as strictly as before, right before it goes.
func (r *Repo) DropMarker(root string, marker settlement.Marker, is lease.Place) error {
	again, _, err := r.find(root, fenceFile)
	if err != nil || !bytes.Equal(again, marker.Raw) {
		return errors.Join(errChanged, err)
	}
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	var held unix.Stat_t
	if err := unix.Fstat(int(directory.Fd()), &held); err != nil || !Leads(held, delivery.Identity{Device: strconv.FormatUint(is.Device, 10), Inode: strconv.FormatUint(is.Inode, 10)}) {
		return errors.Join(errChanged, err)
	}
	return r.remove(root, fenceFile)
}
