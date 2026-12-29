//go:build darwin || linux

package mutation

import (
	"context"
	"time"
)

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
		stamp, ok := stamps[key]
		if !ok {
			return nil, unavailable()
		}
		return observation.again(key, stamp)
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
