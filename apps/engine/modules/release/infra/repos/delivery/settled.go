//go:build darwin || linux

package delivery

import (
	"bytes"
	"context"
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
	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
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

	controls    = regexp.MustCompile("[\x00-\x1f\x7f]")
	refusalForm = regexp.MustCompile(`^[0-9a-f]{32}-refusal\.json$`)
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

func keptOf(r codec.Retained) settled.Kept {
	return settled.Kept{
		Handle: r.Handle, Manifest: r.Manifest, Notes: r.Notes, ID: r.DownloadID, Released: r.ArchiveReleased,
		Operation: optional(r.Operation, operationOf), Preparation: optional(r.Preparation, operationOf),
		Named: r.HelperPresent, Helper: optional(r.Helper, helperOf),
		Staged: optional(r.Staged, func(i codec.StagedIdentity) delivery.Identity { return delivery.Identity(i) }),
	}
}

// find reads a record. One that is no record at all is a failure with a code; none
// is nil without an error.
func (r *Repo) find(root, name string) ([]byte, time.Time, error) {
	return judged(r.read(root, name))
}

func judged(data []byte, written time.Time, err error) ([]byte, time.Time, error) {
	if errors.Is(err, codec.Invalid) || err == nil && data != nil && codec.Damaged(data) {
		return nil, time.Time{}, delivery.Uncertain(settled.RecordInvalid)
	}
	return data, written, err
}

// Ready reads the update that waits for the owner.
func (r *Repo) Ready(root string) (*settled.Kept, settled.Record, error) {
	data, written, err := r.find(root, readyFile)
	if err != nil || data == nil {
		return nil, settled.Record{}, err
	}
	record, err := codec.DecodeRetained(data)
	if err != nil {
		return nil, settled.Record{}, err
	}
	kept := keptOf(*record)
	return &kept, settled.Record{Digest: digestOf(data), Written: written.UnixMilli()}, nil
}

// Receipt reads that of the last settled update.
func (r *Repo) Receipt(root string) (*settled.Receipt, []byte, error) {
	data, _, err := r.find(root, receiptFile)
	if err != nil || data == nil {
		return nil, nil, err
	}
	record, err := codec.DecodeReceipt(data)
	if err != nil {
		return nil, nil, err
	}
	return &settled.Receipt{Kept: keptOf(record.Retained), Phase: record.Phase, Running: record.RunningBuildID}, data, nil
}

// Restore reads a way back. It is a fence, so one of any other form is damaged.
func (r *Repo) Restore(root string) (*settled.Restore, error) {
	data, _, err := r.find(root, restoreFile)
	if err != nil || data == nil {
		return nil, err
	}
	record, err := codec.DecodeRestore(data)
	if err != nil {
		return nil, delivery.Uncertain(settled.RecordInvalid)
	}
	build := func(b codec.Build) release.Build { return release.Build(b) }
	return &settled.Restore{
		Digest: digestOf(data),
		Action: record.Action, Operation: operationOf(record.Operation), Prior: record.PriorPhase,
		NotStartedAt: optional(record.NotStartedAt, build), InstalledBefore: optional(record.InstalledBefore, build),
		Named: record.HelperPresent, Helper: optional(record.Helper, helperOf),
	}, nil
}

// Marker reads the record that a package may still be unpacked.
func (r *Repo) Marker(root string) (*settled.Marker, error) {
	data, _, err := r.find(root, fenceFile)
	if err != nil || data == nil {
		return nil, err
	}
	value, _ := document.Decode(data)
	object, _ := value.(map[string]any)
	handle, named := object["handle"].(string)
	operation, copied := object["operationRoot"].(string)
	if controls.MatchString(handle) || controls.MatchString(operation) {
		return nil, delivery.Uncertain(settled.RecordInvalid)
	}
	keys := []string{"schema", "handle"}
	if _, has := object["operationRoot"]; has {
		keys = append(keys, "operationRoot")
		named = named && copied && check.Fits(operation, 1, 4096)
	}
	return &settled.Marker{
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
		return nil, delivery.Uncertain(settled.JournalInvalid)
	} else if err != nil || data == nil {
		return nil, err
	}
	record, err := codec.ReadJournal(data)
	if err != nil {
		return nil, delivery.Uncertain(settled.JournalInvalid)
	}
	if operationOf(record.Operation) != op {
		return nil, codec.BindingMismatch
	}
	journal := record.Domain()
	return &journal, nil
}

// Allocate never adopts an existing operation, even one with identical bytes.
// A failed publication or sync leaves its directory for reconciliation.
func (r *Repo) Allocate(ctx context.Context, root string, op release.Operation, shared bool, current func() bool) (*delivery.Identity, error) {
	data, valid := slot.Bytes(op, shared)
	if !valid || ctx.Err() != nil {
		return nil, errChanged
	}
	parent, err := stage.Private(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	at := int(parent.Fd())
	if !current() || ctx.Err() != nil {
		return nil, errChanged
	}
	trace.Step("mkdir operation")
	if err := unix.Mkdirat(at, op.ID, 0700); err != nil {
		return nil, err
	}
	created, err := look(at, op.ID)
	if err != nil || created == nil || !created.Private {
		return nil, errChanged
	}
	fd, err := unix.Openat(at, op.ID, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), filepath.Join(root, op.ID))
	defer func() { _ = directory.Close() }()
	var held unix.Stat_t
	if unix.Fstat(fd, &held) != nil || !Leads(held, created.Identity) || r.system.sync(parent) != nil {
		return nil, errChanged
	}
	same := func() bool {
		if !current() {
			return false
		}
		now, err := look(at, op.ID)
		return err == nil && now != nil && now.Private && now.Identity == created.Identity && ctx.Err() == nil
	}
	publisher, err := slot.New(directory)
	if err != nil || !same() {
		return nil, errChanged
	}
	result, err := publisher.Publish(ctx, data)
	if err != nil || result.Decision != install.SlotBindingConfirmed || !same() {
		return nil, errChanged
	}
	return &created.Identity, nil
}

// Bound compares the whole binding.
func (r *Repo) Bound(root string, op release.Operation, shared bool) bool {
	data, _, err := r.read(filepath.Join(root, op.ID), settled.Binding)
	return err == nil && binds(data, op, shared)
}

func binds(data []byte, op release.Operation, shared bool) bool {
	want, ok := slot.Bytes(op, shared)
	return ok && bytes.Equal(data, want)
}

// Refused looks at every refusal beside the folders of the operations.
func (r *Repo) Refused(root string, target release.Build) (bool, error) {
	directory, err := stage.Private(root)
	if err != nil {
		return false, err
	}
	defer func() { _ = directory.Close() }()
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if !refusalForm.MatchString(name) {
			continue
		}
		data, _, err := judged(Read(int(directory.Fd()), name))
		var is struct {
			Schema, Action, Code string
			Operation            codec.Operation
		}
		if err != nil || json.Unmarshal(data, &is) != nil {
			return true, nil
		}
		if is.Schema == refusalSchema && settled.HoldsRestart(target, operationOf(is.Operation), is.Action, is.Code) {
			return true, nil
		}
	}
	return false, nil
}

// MatchingRefusal accepts only the exact persisted apply refusal for this operation.
func (r *Repo) MatchingRefusal(root string, op release.Operation, reason string) bool {
	name := op.ID + "-refusal.json"
	if !refusalForm.MatchString(name) || reason == "" {
		return false
	}
	data, _, err := r.find(root, name)
	if err != nil || data == nil || codec.Damaged(data) {
		return false
	}
	var object, operation, source, target map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || !exactFields(object, "schema", "action", "operation", "code") ||
		json.Unmarshal(object["operation"], &operation) != nil || !exactFields(operation, "operationId", "source", "target") ||
		json.Unmarshal(operation["source"], &source) != nil || !exactFields(source, "digest", "version", "buildId") ||
		json.Unmarshal(operation["target"], &target) != nil || !exactFields(target, "digest", "version", "buildId") {
		return false
	}
	var record struct {
		Schema    string          `json:"schema"`
		Action    string          `json:"action"`
		Operation codec.Operation `json:"operation"`
		Code      string          `json:"code"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(&record) == nil && record.Schema == refusalSchema && record.Action == "apply" &&
		record.Operation == recordOf(op) && record.Code == reason
}

func exactFields(object map[string]json.RawMessage, keys ...string) bool {
	if len(object) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			return false
		}
	}
	return true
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

func keptFields(kept settled.Kept) fields {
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
func (r *Repo) Keep(root string, kept settled.Kept, expected string) (string, error) {
	if expected == "" {
		return "", errChanged
	}
	record := keptFields(kept)
	// A completed receipt must never authorize removal of a staged bundle.
	if i := kept.Staged; i != nil {
		record = append(record, field{"stagedIdentity", fields{{"dev", i.Device}, {"ino", i.Inode}, {"birthtimeNs", i.Birth}}})
	}
	data, err := encode(record)
	if err != nil {
		return "", err
	}
	if _, err := codec.DecodeRetained(data); err != nil {
		return "", err
	}
	if err := r.writeOver(root, readyFile, data, expected); err != nil {
		return "", err
	}
	return digestOf(data), nil
}

// KeepReceipt writes that of a settled update over the last one.
func (r *Repo) KeepReceipt(root string, receipt settled.Receipt, at int64) error {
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
func (r *Repo) KeepExit(root string, restore settled.Restore) error {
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

// Staged observes the entire namespace through the same held directory.
func (r *Repo) Staged(root string, op release.Operation, shared bool, expected delivery.Identity, how settled.Removal) bool {
	held, err := hold(root, op.ID)
	if err != nil {
		return false
	}
	defer held.close()
	names, err := held.itself.Readdirnames(-1)
	if err != nil || len(names) < 2 || !how.Allows(names) {
		return false
	}
	at := int(held.itself.Fd())
	binding, _, err := Read(at, settled.Binding)
	if err != nil || !binds(binding, op, shared) {
		return false
	}
	actual, mode, uid, err := Metadata(at, settled.Copy)
	return err == nil && actual == expected && mode&unix.S_IFMT == unix.S_IFDIR && mode&0722 == 0700 && int(uid) == unix.Geteuid() && held.placed() == nil
}

// DropCopy checks the folder and removes the copy through one handle on it, so what
// takes its place meanwhile keeps its own.
func (r *Repo) DropCopy(root string, op release.Operation, shared bool, how settled.Removal, staged *delivery.Identity) error {
	held, err := hold(root, op.ID)
	if err != nil {
		return err
	}
	defer held.close()
	names, err := held.itself.Readdirnames(-1)
	if err != nil {
		return err
	}
	binding, _, err := Read(int(held.itself.Fd()), settled.Binding)
	if err != nil || !binds(binding, op, shared) || !how.Allows(names) {
		return errors.Join(errChanged, err)
	}
	// Recheck through the held parent after the effect or a lost reply.
	// An unexpected entry, including another copy, keeps the ready witness.
	confirm := func() error {
		if err := r.system.sync(held.itself); err != nil {
			return err
		}
		dir, err := held.below.Open(".")
		if err != nil {
			return err
		}
		defer func() { _ = dir.Close() }()
		names, err := dir.Readdirnames(-1)
		if err != nil || !how.Allows(names) || slices.Contains(names, settled.Copy) {
			return errChanged
		}
		now, _, err := Read(int(dir.Fd()), settled.Binding)
		if err != nil || !bytes.Equal(binding, now) {
			return errChanged
		}
		return held.placed()
	}
	trace.Step("rm " + settled.Copy)
	if staged == nil && how != settled.AtStartup {
		return errChanged
	}
	actual, mode, uid, err := Metadata(int(held.itself.Fd()), settled.Copy)
	if errors.Is(err, unix.ENOENT) {
		// Either the move never happened or a previous removal lost its reply.
		// Never call RemoveAll on an absent name: a stranger may take it.
		return confirm()
	}
	// A legacy record can prove absence, never ownership of a present copy.
	if staged == nil {
		return errChanged
	}
	if err != nil {
		return errChanged
	}
	device, err := strconv.ParseUint(held.is.Device, 10, 64)
	if err != nil {
		return errChanged
	}
	witness := *staged
	if how == settled.AtStartup && staged.Names(actual, device) {
		// The Mac may have started since, and numbered the same disk anew.
		witness = actual
	}
	if actual != witness || mode&unix.S_IFMT != unix.S_IFDIR || mode&0o722 != 0o700 || int(uid) != unix.Geteuid() || held.placed() != nil {
		return errChanged
	}
	// Open the bundle itself. A replacement under the old name must
	// never become the root of a recursive deletion.
	bundle, err := held.below.OpenRoot(settled.Copy)
	if err != nil {
		return err
	}
	defer func() { _ = bundle.Close() }()
	opened, err := bundle.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = opened.Close() }()
	var pinned unix.Stat_t
	if unix.Fstat(int(opened.Fd()), &pinned) != nil || !Leads(pinned, witness) {
		return errChanged
	}
	current := func() bool {
		actual, mode, uid, err := Metadata(int(held.itself.Fd()), settled.Copy)
		return err == nil && actual == witness && mode&unix.S_IFMT == unix.S_IFDIR && mode&0o722 == 0o700 && int(uid) == unix.Geteuid() && held.placed() == nil
	}
	entries, err := opened.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !current() {
			return errChanged
		}
		if err := r.system.clear(bundle, entry); err != nil {
			return err
		}
	}
	if !current() {
		return errChanged
	}
	if err := r.system.unlink(int(held.itself.Fd()), settled.Copy, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return confirm()
}

// DropReady removes the update that waited for the owner.
func (r *Repo) DropReady(root, digest string, owner repo.DeliveryOwner) error {
	return r.retireRecord(root, readyFile, digest, owner, nil)
}

// DropRestore removes a way back.
func (r *Repo) DropRestore(root, digest string, owner repo.DeliveryOwner) error {
	return r.retireRecord(root, restoreFile, digest, owner, nil)
}

// DropMarker reads the marker again, as strictly as before, and removes it through
// the same handle on its folder.
func (r *Repo) DropMarker(root string, marker settled.Marker, is lease.Place) error {
	directory, err := stage.Private(root)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	var held unix.Stat_t
	if err := unix.Fstat(int(directory.Fd()), &held); err != nil || !Leads(held, delivery.Identity{Device: strconv.FormatUint(is.Device, 10), Inode: strconv.FormatUint(is.Inode, 10)}) {
		return errors.Join(errChanged, err)
	}
	again, _, err := judged(Read(int(directory.Fd()), fenceFile))
	if err != nil || !bytes.Equal(again, marker.Raw) {
		return errors.Join(errChanged, err)
	}
	return r.drop(directory, fenceFile)
}
