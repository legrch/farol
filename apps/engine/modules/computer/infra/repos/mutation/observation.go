//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/progress"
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

// listingBatch is how many names a listing hands over at once, and so how many
// records of a streaming observation are in memory together.
const listingBatch = 256

// maxReaders bounds the records that are read and decoded at once.
const maxReaders = 8

// recordReader decodes one record on its own and returns what is left to count.
type recordReader func(key string, raw []byte) recordStep

// recordStamp is what a streaming observation keeps of a record once its bytes
// were read: enough to see that the name still holds the same unchanged file.
type recordStamp struct {
	dev, ino, size uint64
	mtime, ctime   unix.Timespec
	// sum is kept of a record that had changed just before it was read: the
	// file system could stamp a later change of it with the same times.
	sum       *[sha256.Size]byte
	confirmed bool
}

// stampMargin is how long before its read a record must have changed for its
// times alone to show a later change: many ticks of the clock that stamps files.
const stampMargin = 100 * time.Millisecond

func stampOf(s unix.Stat_t) recordStamp {
	return recordStamp{dev: uint64(s.Dev), ino: uint64(s.Ino), size: uint64(s.Size), mtime: s.Mtim, ctime: s.Ctim}
}

// stampRead is the stamp of bytes whose reading began at read. A time that is
// not older than the margin, also one in the future, keeps their digest.
func stampRead(s unix.Stat_t, raw []byte, read time.Time) recordStamp {
	stamp, horizon := stampOf(s), read.Add(-stampMargin)
	if !time.Unix(s.Mtim.Unix()).Before(horizon) || !time.Unix(s.Ctim.Unix()).Before(horizon) {
		sum := sha256.Sum256(raw)
		stamp.sum = &sum
	}
	return stamp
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
	progress.Add(o.ctx, 1)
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
func (o *nativeSettledObservation) each(visit func(name string) error) error {
	return o.listing(func(names []string) error {
		for _, name := range names {
			if err := visit(name); err != nil {
				return err
			}
		}
		return nil
	})
}

// listing lists the namespace in batches and calls visit with each. Nothing
// about the listing is retained, and only the directory descriptor stays open,
// so the count of records is bounded by neither memory nor descriptors. Any name
// that is not a canonical record key refuses.
func (o *nativeSettledObservation) listing(visit func(names []string) error) error {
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

// walk reads names in batches through read until its end and calls visit with
// each batch. A failed read outranks every name in the batch it returned, so an
// invalid name cannot mask a failed directory read.
func (o *nativeSettledObservation) walk(read func(int) ([]string, error), visit func(names []string) error) error {
	for {
		if o.ctx != nil && o.ctx.Err() != nil {
			return unavailable()
		}
		batch, readErr := read(listingBatch)
		if readErr != nil && readErr != io.EOF {
			return unavailable()
		}
		for _, name := range batch {
			if !validKey(name) {
				return settledRefusal()
			}
		}
		progress.Add(o.ctx, len(batch))
		if err := visit(batch); err != nil {
			return err
		}
		switch {
		case readErr == io.EOF:
			return nil
		case len(batch) == 0:
			return unavailable()
		}
	}
}

// load opens one record and reads it whole, once: a private regular file that is
// the same, unchanged, before and after the read and still under its name. It
// closes the descriptor again. It does not check the store: listing does that
// before and after it lists, not around each batch, and the records are reached
// through the pinned directory.
func (o *nativeSettledObservation) load(key string) ([]byte, unix.Stat_t, error) {
	var none unix.Stat_t
	fd, err := unix.Openat(o.d.dir, key, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, none, unavailable()
	}
	file := os.NewFile(uintptr(fd), key)
	o.observe(key)
	// Counted when the file answered, so a read that hangs stands still.
	defer progress.Add(o.ctx, 1)
	before, err := descriptor.Stat(fd)
	var raw []byte
	var after, named unix.Stat_t
	if err == nil && descriptor.Private(before, unix.S_IFREG, 0600, o.d.root.OwnerUID) && before.Size >= 1 && before.Size <= maxRecordBytes {
		// One byte more than the size, so that a file that grew does not end.
		raw = make([]byte, before.Size+1)
		n, readErr := file.ReadAt(raw, 0)
		after, err = descriptor.Stat(fd)
		if readErr != io.EOF || n != int(before.Size) {
			raw = nil
		} else {
			raw = raw[:n]
		}
	}
	nameErr := unix.Fstatat(o.d.dir, key, &named, unix.AT_SYMLINK_NOFOLLOW)
	if closeErr := file.Close(); closeErr != nil || err != nil || nameErr != nil || raw == nil || !descriptor.Stable(before, after) || !descriptor.Stable(after, named) {
		return nil, none, unavailable()
	}
	return raw, before, nil
}

func (o *nativeSettledObservation) observe(key string) {
	if o.d.opened != nil {
		o.d.opened(key)
	}
}

// stream hands every record to visit, one at a time and in the order of the
// listing. It returns a stamp per record for confirm.
//
// Error precedence is the one the hold-everything inspection had. A names-only
// listing runs first and refuses a name that is not a record key before any
// record is opened. Then a record that cannot be observed (unavailable) outranks
// a record that fails qualification, so visit is not called again after its
// first error but the remaining records are still read.
func (o *nativeSettledObservation) stream(visit func(key string, raw []byte) error) (map[string]recordStamp, error) {
	if err := o.streamNames(); err != nil {
		return nil, err
	}
	return o.streamRecords(func(key string, raw []byte) recordStep {
		return func() error { return visit(key, raw) }
	}, nil)
}

// streamNames is the names-only listing: it refuses a name that is not a record
// key before any record is opened.
func (o *nativeSettledObservation) streamNames() error {
	return o.each(func(string) error { return nil })
}

// streamRecords is the record pass of stream. read runs for several records at
// once and only looks at its own; the step it returns runs alone, in the order
// of the listing. late, when set, is an error the caller could only learn after
// the names pass (an invalid selection); it ranks with a qualification error,
// below an unobservable record, and is returned even when there is no record.
//
// At most one batch of records is in memory, and one descriptor per reader is
// open.
func (o *nativeSettledObservation) streamRecords(read recordReader, late error) (map[string]recordStamp, error) {
	stamps := make(map[string]recordStamp)
	visitErr := late
	var steps [listingBatch]recordStep
	var found [listingBatch]recordStamp
	err := o.listing(func(names []string) error {
		failed := o.together(len(names), func(n int) error {
			began := time.Now()
			raw, stat, err := o.load(names[n])
			if err != nil {
				return err
			}
			found[n], steps[n] = stampRead(stat, raw, began), read(names[n], raw)
			return nil
		})
		if failed != nil {
			return failed
		}
		for n, key := range names {
			if o.ctx != nil && o.ctx.Err() != nil {
				return unavailable()
			}
			if _, duplicate := stamps[key]; duplicate {
				return settledRefusal()
			}
			stamps[key] = found[n]
			if visitErr == nil {
				visitErr = steps[n]()
			}
			steps[n] = nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if visitErr != nil {
		return nil, visitErr
	}
	return stamps, nil
}

// together runs do for 0 to count-1 on a few readers and returns the error of
// the lowest one that failed.
func (o *nativeSettledObservation) together(count int, do func(int) error) error {
	errs := make([]error, count)
	var next atomic.Int64
	var readers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), maxReaders, count) {
		readers.Go(func() {
			for n := int(next.Add(1)) - 1; n < count; n = int(next.Add(1)) - 1 {
				if o.ctx != nil && o.ctx.Err() != nil {
					errs[n] = unavailable()
					continue
				}
				errs[n] = do(n)
			}
		})
	}
	readers.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// confirm lists the namespace once more and requires the same names, each still
// the unchanged file it was read as. A writer that ignores the lock is seen by
// that. Only a record whose times could hide a change is read again.
func (o *nativeSettledObservation) confirm(stamps map[string]recordStamp) error {
	left := len(stamps)
	err := o.listing(func(names []string) error {
		// The stamps are only looked at while the readers run.
		failed := o.together(len(names), func(n int) error {
			stamp, ok := stamps[names[n]]
			if !ok {
				return unavailable()
			}
			if stamp.sum != nil {
				_, err := o.again(names[n], stamp)
				return err
			}
			var named unix.Stat_t
			if unix.Fstatat(o.d.dir, names[n], &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !o.unchanged(stamp, named) {
				return unavailable()
			}
			progress.Add(o.ctx, 1)
			return nil
		})
		if failed != nil {
			return failed
		}
		for _, key := range names {
			stamp := stamps[key]
			if stamp.confirmed {
				return unavailable()
			}
			stamp.confirmed = true
			stamps[key] = stamp
			left--
		}
		return nil
	})
	if err != nil || left != 0 {
		return unavailable()
	}
	return o.check()
}

// again reads a record once more: the same unchanged file and, where its times
// could hide a change, the same bytes.
func (o *nativeSettledObservation) again(key string, stamp recordStamp) ([]byte, error) {
	raw, stat, err := o.load(key)
	if err != nil || !o.unchanged(stamp, stat) || stamp.sum != nil && sha256.Sum256(raw) != *stamp.sum {
		return nil, unavailable()
	}
	return raw, nil
}

// unchanged reports whether named is still the private file the stamp was taken
// of.
func (o *nativeSettledObservation) unchanged(stamp recordStamp, named unix.Stat_t) bool {
	now := stampOf(named)
	now.sum, now.confirmed = stamp.sum, stamp.confirmed
	return now == stamp && descriptor.Private(named, unix.S_IFREG, 0600, o.d.root.OwnerUID)
}
