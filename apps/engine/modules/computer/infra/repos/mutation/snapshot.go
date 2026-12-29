//go:build darwin || linux

package mutation

import (
	"context"
	"io"
	"os"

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

// InspectStagingProcesses is read-only and borrows the same writer and pinned
// inventory. Eligibility is a snapshot, not an admission or process fence.
func (r *Repository) InspectStagingProcesses(ctx context.Context, selection SettledSelection) (bool, error) {
	return r.inspectProcessHistory(ctx, selection, maxPreservedRecords, freshInventoryBytes, qualifyStagingHistory)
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
