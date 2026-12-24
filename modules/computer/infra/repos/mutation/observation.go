//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"sort"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

type settledFile struct {
	key     string
	file    *os.File
	initial unix.Stat_t
}

type nativeSettledObservation struct {
	d           *disk
	files       []settledFile
	recordCount int
	maxBytes    int64           // optional additional memory budget for the bounded staging inspection
	ctx         context.Context // optional cancellation for borrowed fresh inspection
}

// recordWitness is what a streaming observation remembers of a record whose
// descriptor it has already closed: the stable stat and the digest of its bytes.
type recordWitness struct {
	stat    unix.Stat_t
	digest  [sha256.Size]byte
	checked bool
}

func inspectSettledExisting(ctx context.Context, root Root, expected [settledRecordCount]ExpectedSettledRecord, visit func(SettledInspection) error) (*SettledInspection, error) {
	var result *SettledInspection
	err := inspectSettledNative(ctx, root, settledRecordCount, func(o settledObservation) (err error) {
		result, err = observeSettled(ctx, expected, o, visit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func inspectInterruptedChatSettledExisting(ctx context.Context, root Root, expected [interruptedChatSettledRecordCount]ExpectedSettledRecord, visit func(InterruptedChatSettledInspection) error) (*InterruptedChatSettledInspection, error) {
	var result *InterruptedChatSettledInspection
	err := inspectSettledNative(ctx, root, interruptedChatSettledRecordCount, func(o settledObservation) (err error) {
		result, err = observeInterruptedChatSettled(ctx, expected, o, visit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func inspectSettledNative(ctx context.Context, root Root, count int, observe func(settledObservation) error) (err error) {
	// Preserve the two named settled policies' exact inventory bounds.
	if count != settledRecordCount && count != interruptedChatSettledRecordCount {
		return settledRefusal()
	}
	return inspectBoundedNative(ctx, root, count, observe)
}

// Shared storage observation only; public policy selection remains separate.
func inspectBoundedNative(ctx context.Context, root Root, count int, observe func(settledObservation) error) (err error) {
	if ctx == nil || ctx.Err() != nil || count < 1 || count > maxPreservedRecords || observe == nil {
		return unavailable()
	}
	// Existing owner only: no O_CREAT, mkdir, repair, sync or publication.
	d, err := openNativeMode(ctx, root, false)
	if err != nil {
		return err
	}
	o := &nativeSettledObservation{d: d, recordCount: count}
	defer func() {
		var closeErr error
		for _, f := range o.files {
			closeErr = errors.Join(closeErr, f.file.Close())
		}
		closeErr = errors.Join(closeErr, d.close())
		if closeErr != nil || ctx.Err() != nil {
			err = unavailable()
		}
	}()
	return observe(o)
}

func (o *nativeSettledObservation) check() error {
	d := o.d
	if o.ctx != nil && o.ctx.Err() != nil {
		return unavailable()
	}
	if d.check() != nil {
		return unavailable()
	}
	// Ancestor path identities are pinned by d.check; the private state root,
	// mutations directory and lock must also retain their complete versions.
	for _, p := range d.pins[len(d.pins)-2:] {
		now, err := descriptor.Stat(p.fd)
		if err != nil || !descriptor.Stable(p.initial, now) {
			return unavailable()
		}
	}
	lock, err := descriptor.Stat(d.lock)
	if err != nil || lock.Size != 0 || !descriptor.Stable(d.lockIdentity, lock) {
		return unavailable()
	}
	return nil
}

func (o *nativeSettledObservation) names() ([]string, error) {
	if o.check() != nil {
		return nil, unavailable()
	}
	fd, err := unix.Openat(o.d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unavailable()
	}
	f := os.NewFile(uintptr(fd), "settled-mutation-inventory")
	names, readErr := f.Readdirnames(o.recordCount + 1)
	// Explicit EOF qualification covers the complete bounded namespace, even
	// when Readdirnames returns its partial final batch with a nil error.
	extra, endErr := f.Readdirnames(1)
	closeErr := f.Close()
	if closeErr != nil || (readErr != nil && readErr != io.EOF) || endErr != io.EOF || len(extra) != 0 || len(names) != o.recordCount || o.check() != nil {
		return nil, unavailable()
	}
	sort.Strings(names)
	for _, key := range names {
		if !validKey(key) {
			return nil, settledRefusal()
		}
	}
	for n := 1; n < len(names); n++ {
		if names[n-1] == names[n] {
			return nil, settledRefusal()
		}
	}
	return names, nil
}

func (o *nativeSettledObservation) read(f settledFile) ([]byte, error) {
	before, err := descriptor.Stat(int(f.file.Fd()))
	if err != nil || !descriptor.Stable(f.initial, before) || !descriptor.Private(before, unix.S_IFREG, 0600, o.d.root.OwnerUID) || before.Size < 1 || before.Size > maxRecordBytes {
		return nil, unavailable()
	}
	// SectionReader uses fresh positioned reads without sharing an offset.
	raw, readErr := io.ReadAll(io.NewSectionReader(f.file, 0, maxRecordBytes+1))
	after, statErr := descriptor.Stat(int(f.file.Fd()))
	var named unix.Stat_t
	nameErr := unix.Fstatat(o.d.dir, f.key, &named, unix.AT_SYMLINK_NOFOLLOW)
	if readErr != nil || statErr != nil || nameErr != nil || len(raw) != int(before.Size) || !descriptor.Stable(before, after) || !descriptor.Stable(after, named) || o.check() != nil {
		return nil, unavailable()
	}
	return raw, nil
}

func (o *nativeSettledObservation) inventory() ([]settledBytes, error) {
	names, err := o.names()
	if err != nil {
		return nil, err
	}
	entries := make([]settledBytes, 0, len(names))
	var totalBytes int64
	for _, key := range names {
		fd, err := unix.Openat(o.d.dir, key, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, unavailable()
		}
		f := settledFile{key: key, file: os.NewFile(uintptr(fd), key)}
		// Retain even an unqualified descriptor so every exit closes exactly
		// the handles opened by this inspection, after the observation ends.
		o.files = append(o.files, f)
		f.initial, err = descriptor.Stat(fd)
		if err != nil {
			return nil, unavailable()
		}
		o.files[len(o.files)-1] = f
		if o.maxBytes > 0 {
			if f.initial.Size < 0 || f.initial.Size > o.maxBytes-totalBytes {
				return nil, unavailable()
			}
			totalBytes += f.initial.Size
		}
		raw, err := o.read(f)
		if err != nil {
			return nil, err
		}
		entries = append(entries, settledBytes{key: key, raw: raw})
	}
	return entries, nil
}

func (o *nativeSettledObservation) recheck(entries []settledBytes) error {
	names, err := o.names()
	if err != nil || len(o.files) != o.recordCount || len(entries) != o.recordCount {
		return unavailable()
	}
	for n, f := range o.files {
		if names[n] != f.key || entries[n].key != f.key {
			return unavailable()
		}
		raw, err := o.read(f)
		if err != nil || !bytes.Equal(raw, entries[n].raw) {
			return unavailable()
		}
	}
	// A later record read must not hide a change to an earlier pinned record.
	// Qualify all descriptor/name versions again after the fresh byte pass.
	for _, f := range o.files {
		if o.ctx != nil && o.ctx.Err() != nil {
			return unavailable()
		}
		current, err := descriptor.Stat(int(f.file.Fd()))
		var named unix.Stat_t
		if err != nil || !descriptor.Stable(f.initial, current) || unix.Fstatat(o.d.dir, f.key, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(current, named) {
			return unavailable()
		}
	}
	return o.check()
}

func (o *nativeSettledObservation) metadata() SettledInspection {
	d := o.d
	p := d.pins[len(d.pins)-1].initial
	return SettledInspection{Root: d.root, MutationsDevice: uint64(p.Dev), MutationsInode: p.Ino, LockDevice: uint64(d.lockIdentity.Dev), LockInode: d.lockIdentity.Ino}
}

// each lists the namespace in batches and calls visit once per record name.
// Nothing about the listing is retained, and only the directory descriptor stays
// open, so the count of records is bounded by neither memory nor descriptors.
// Any name that is not a canonical record key refuses.
func (o *nativeSettledObservation) each(visit func(name string) error) error {
	if o.check() != nil {
		return unavailable()
	}
	fd, err := unix.Openat(o.d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return unavailable()
	}
	f := os.NewFile(uintptr(fd), "settled-mutation-inventory")
	walkErr := o.walk(f.Readdirnames, visit)
	closeErr := f.Close()
	if walkErr != nil {
		return walkErr
	}
	if closeErr != nil {
		return unavailable()
	}
	return o.check()
}

// walk reads names in batches through read until its end and calls visit for
// each. A failed read outranks every name in the batch it returned, so an
// invalid name cannot mask a failed directory read.
func (o *nativeSettledObservation) walk(read func(int) ([]string, error), visit func(name string) error) error {
	for {
		if o.ctx != nil && o.ctx.Err() != nil {
			return unavailable()
		}
		batch, readErr := read(256)
		if readErr != nil && readErr != io.EOF {
			return unavailable()
		}
		for _, name := range batch {
			if !validKey(name) {
				return settledRefusal()
			}
			if err := visit(name); err != nil {
				return err
			}
		}
		switch {
		case readErr == io.EOF:
			return nil
		case len(batch) == 0:
			return unavailable()
		}
	}
}

// load opens one record, reads and verifies it exactly as read does, and closes
// the descriptor again. It returns the bytes and the stat they were read under.
func (o *nativeSettledObservation) load(key string) ([]byte, unix.Stat_t, error) {
	fd, err := unix.Openat(o.d.dir, key, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unix.Stat_t{}, unavailable()
	}
	f := settledFile{key: key, file: os.NewFile(uintptr(fd), key)}
	f.initial, err = descriptor.Stat(fd)
	var raw []byte
	if err == nil {
		raw, err = o.read(f)
	}
	if closeErr := f.file.Close(); closeErr != nil || err != nil {
		return nil, unix.Stat_t{}, unavailable()
	}
	return raw, f.initial, nil
}

// stream hands every record to visit, one at a time, with at most one record
// descriptor open. It returns a witness per record for restream.
//
// Error precedence is the one the hold-everything inspection had. A names-only
// listing runs first and refuses a name that is not a record key before any
// record is opened. Then a record that cannot be observed (unavailable) outranks
// a record that fails qualification, so visit is not called again after its
// first error but the remaining records are still read.
func (o *nativeSettledObservation) stream(visit func(key string, raw []byte) error) (map[string]recordWitness, error) {
	if err := o.streamNames(); err != nil {
		return nil, err
	}
	return o.streamRecords(visit, nil)
}

// streamNames is the names-only listing: it refuses a name that is not a record
// key before any record is opened.
func (o *nativeSettledObservation) streamNames() error {
	return o.each(func(string) error { return nil })
}

// streamRecords is the record pass of stream. late, when set, is an error the
// caller could only learn after the names pass (an invalid selection); it ranks
// with a qualification error, below an unobservable record, and is returned even
// when there is no record to visit.
func (o *nativeSettledObservation) streamRecords(visit func(key string, raw []byte) error, late error) (map[string]recordWitness, error) {
	witnesses := make(map[string]recordWitness)
	visitErr := late
	err := o.each(func(key string) error {
		if _, duplicate := witnesses[key]; duplicate {
			return settledRefusal()
		}
		raw, initial, err := o.load(key)
		if err != nil {
			return err
		}
		witnesses[key] = recordWitness{stat: initial, digest: sha256.Sum256(raw)}
		if visitErr == nil {
			visitErr = visit(key, raw)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if visitErr != nil {
		return nil, visitErr
	}
	return witnesses, nil
}

// restream repeats stream's observation and requires the same namespace, the
// same stat and the same bytes for every record. A final stat of every name
// catches a record changed after its own second read.
func (o *nativeSettledObservation) restream(witnesses map[string]recordWitness) error {
	remaining := len(witnesses)
	err := o.each(func(key string) error {
		w, ok := witnesses[key]
		if !ok || w.checked {
			return unavailable()
		}
		raw, initial, err := o.load(key)
		if err != nil || !descriptor.Stable(w.stat, initial) || sha256.Sum256(raw) != w.digest {
			return unavailable()
		}
		w.checked = true
		witnesses[key] = w
		remaining--
		return nil
	})
	if err != nil || remaining != 0 {
		return unavailable()
	}
	return o.sweep(witnesses)
}

// sweep stats every name once more and requires the stat each record had when
// it was first read.
func (o *nativeSettledObservation) sweep(witnesses map[string]recordWitness) error {
	for key, w := range witnesses {
		if o.ctx != nil && o.ctx.Err() != nil {
			return unavailable()
		}
		var named unix.Stat_t
		if unix.Fstatat(o.d.dir, key, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(w.stat, named) {
			return unavailable()
		}
	}
	return o.check()
}
