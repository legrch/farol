//go:build darwin || linux

package admission

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// patience bounds the wait for the lock, pause is between two attempts. A
	// holder keeps it for one record and its two syncs, the first one for its
	// sweep as well.
	patience = 2 * time.Second
	pause    = 2 * time.Millisecond
)

var errBusy = errors.New("admission: the record directory stayed locked")

// hold opens the record directory and takes its exclusive kernel lock, which
// closing the directory releases. Every admission and release runs under it, the
// sweep included: a removal is by name, so without it one repository could
// remove the record that another one, here or in another process, has just made
// after the same expired one. There is no lock file. The TypeScript provider
// does not take this lock: only one of the two owners runs at a time.
func (r *Repository) hold(ctx context.Context) (directory, error) {
	records, err := r.directory()
	if err != nil {
		return directory{}, err
	}
	if err := r.lock(ctx, records); err != nil {
		return directory{}, errors.Join(err, records.file.Close())
	}
	return records, nil
}

// lock tries without blocking in the kernel, so that the context and the bound
// stay in force. The caller checks the path again: the wait may outlast a swap.
func (r *Repository) lock(ctx context.Context, records directory) error {
	expired := time.After(patience)
	for {
		err := r.system.flock(records.descriptor(), unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-expired:
			return errBusy
		case <-time.After(pause):
		}
	}
}
