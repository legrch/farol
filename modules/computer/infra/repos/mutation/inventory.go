//go:build darwin || linux

package mutation

import (
	"context"
	"io"
	"os"
	"slices"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// This is a resource budget, not permission to remove retained history. It
// bounds the staging inspection, which holds every descriptor and record in
// memory; fresh startup streams its records and has no count or size budget.
const freshInventoryBytes = 64 * 1024 * 1024

func closeFreshFiles(ctx context.Context, files []settledFile, closeFile func(*os.File) error) error {
	failed := false
	for _, file := range files {
		if closeFile(file.file) != nil {
			failed = true
		}
	}
	if failed || ctx.Err() != nil {
		return unavailable()
	}
	return nil
}

// InspectFreshProcesses borrows this already-held writer lock and existing
// record reader. It performs no recovery, PID lookup, write or state transition.
// It streams the namespace, reading each record once, so neither the number nor
// the size of retained records can refuse it; every record is still decoded and
// bound to its group, and a last listing requires the same unchanged files.
func (r *Repository) InspectFreshProcesses(ctx context.Context, selection SettledSelection) (bool, error) {
	return r.inspectProcessHistoryStream(ctx, selection, nil)
}

// InspectStagingProcesses is read-only and borrows the same writer and pinned
// inventory. Eligibility is a snapshot, not an admission or process fence.
func (r *Repository) InspectStagingProcesses(ctx context.Context, selection SettledSelection) (bool, error) {
	return r.inspectProcessHistory(ctx, selection, maxPreservedRecords, freshInventoryBytes, qualifyStagingHistory)
}

// borrowDisk returns a copy of the repository's already-held disk, with the
// pins of the state root and mutations directory captured now, after the
// writer's own allowed lock creation. The copy owns no descriptor. The caller
// holds r.mu.
func (r *Repository) borrowDisk(ctx context.Context) (*disk, error) {
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	d, ok := r.disk.(*disk)
	if !ok {
		return nil, unavailable()
	}
	// Borrow the same descriptors. Capture current versions after the writer's
	// own allowed lock creation; identity/mode continuity was checked by ready.
	copy := *d
	copy.pins = slices.Clone(d.pins)
	for n := len(copy.pins) - 2; n < len(copy.pins); n++ {
		var err error
		copy.pins[n].initial, err = descriptor.Stat(copy.pins[n].fd)
		if err != nil {
			return nil, unavailable()
		}
	}
	return &copy, nil
}

// inspectProcessHistoryStream qualifies the whole retained namespace, reading
// every record once, without holding more than a batch of records' bytes.
// qualified, when set, runs after qualification and before the final recheck.
func (r *Repository) inspectProcessHistoryStream(ctx context.Context, selection SettledSelection, qualified func()) (bool, error) {
	if r == nil || ctx == nil {
		return false, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.qualifyHistoryLocked(ctx, selection, false, qualified)
}

// qualifyHistoryLocked is inspectProcessHistoryStream under the lock the caller
// holds. named says that the caller has just listed every name under this lock
// and each is a record's.
func (r *Repository) qualifyHistoryLocked(ctx context.Context, selection SettledSelection, named bool, qualified func()) (unknown bool, err error) {
	borrowed, err := r.borrowDisk(ctx)
	if err != nil {
		return false, err
	}
	observation := &nativeSettledObservation{d: borrowed, ctx: ctx}
	// Names are checked before the selection, as the hold-everything inspection
	// did: a stage file refuses as not settled even for an invalid selection.
	if !named {
		if err := observation.streamNames(); err != nil {
			return false, err
		}
	}
	q, selectionErr := newHistoryQualifier(ctx, selection)
	read := func(string, []byte) recordStep { return nil }
	if selectionErr == nil {
		read = q.read
	}
	stamps, err := observation.streamRecords(read, selectionErr)
	if err != nil {
		return false, err
	}
	// A record a later one asks for is read again, and must be the same file.
	q.fetch = func(key string) ([]byte, error) {
		raw, stat, err := observation.load(key)
		if stamp, ok := stamps[key]; err != nil || !ok || !observation.unchanged(stamp, stat) {
			return nil, unavailable()
		}
		return raw, nil
	}
	unknown, err = q.finish()
	if err != nil {
		return false, err
	}
	if qualified != nil {
		qualified()
	}
	if observation.confirm(stamps) != nil || ctx.Err() != nil {
		return unknown, unavailable()
	}
	r.unsettled = make(map[string]time.Time, len(q.unsettledWrites))
	for _, key := range q.unsettledWrites {
		at := stamps[key].mtime
		r.unsettled[key] = time.Unix(at.Unix())
	}
	return unknown, nil
}

func (r *Repository) inspectProcessHistory(ctx context.Context, selection SettledSelection, maxEntries int, maxBytes int64, qualify func([]settledBytes, SettledSelection) (bool, error)) (unknown bool, err error) {
	if r == nil || ctx == nil || maxBytes <= 0 {
		return false, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	borrowed, err := r.borrowDisk(ctx)
	if err != nil {
		return false, err
	}
	fd, err := unix.Openat(borrowed.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, unavailable()
	}
	f := os.NewFile(uintptr(fd), "retained-process-inventory")
	var names []string
	var namesBytes uint64
	var readErr error
	for {
		if ctx.Err() != nil {
			readErr = unavailable()
			break
		}
		var batch []string
		batch, readErr = f.Readdirnames(256)
		if len(batch) == 0 && readErr == nil {
			readErr = unavailable()
			break
		}
		for _, name := range batch {
			namesBytes += uint64(len(name)) + 512
			if namesBytes > freshInventoryBytes || (maxEntries > 0 && len(names) >= maxEntries) {
				readErr = unavailable()
				break
			}
			names = append(names, name)
		}
		if readErr != nil {
			break
		}
	}
	closeErr := f.Close()
	if closeErr != nil || readErr != io.EOF {
		return false, unavailable()
	}
	observation := &nativeSettledObservation{d: borrowed, recordCount: len(names), maxBytes: maxBytes, ctx: ctx}
	defer func() {
		if closeFreshFiles(ctx, observation.files, (*os.File).Close) != nil {
			err = unavailable()
		}
	}()
	entries, err := observation.inventory()
	if err != nil {
		return false, err
	}
	unknown, err = qualify(entries, selection)
	if err != nil {
		return false, err
	}
	if observation.recheck(entries) != nil || ctx.Err() != nil {
		return unknown, unavailable()
	}
	return unknown, nil
}
