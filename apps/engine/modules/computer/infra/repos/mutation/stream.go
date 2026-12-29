//go:build darwin || linux

package mutation

import (
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/progress"
	"golang.org/x/sys/unix"
)

// listingBatch is how many names a listing hands over at once, and so how many
// records of a streaming observation are in memory together.
const listingBatch = 256

// maxReaders bounds the records that are read and decoded at once.
const maxReaders = 8

// recordReader decodes one record on its own and returns what is left to count.
type recordReader func(key string, raw []byte) recordStep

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
