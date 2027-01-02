//go:build darwin || linux

package mutation

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/history"
)

// qualifyHistoryLocked qualifies the whole retained namespace, reading every
// record once, without holding more than a batch of records' bytes. The caller
// holds r.mu. named says that the caller has just listed every name under this
// lock and each is a record's. qualified, when set, runs after qualification and
// before the final recheck.
func (r *Repo) qualifyHistoryLocked(ctx context.Context, selection SettledSelection, named bool, qualified func()) (unknown bool, err error) {
	borrowed, err := r.borrowDisk(ctx)
	if err != nil {
		return false, err
	}
	observation := &disk.NativeSettledObservation{
		D:   borrowed,
		Ctx: ctx,
	}
	// Names are checked before the selection, as the hold-everything inspection
	// did: a stage file refuses as not settled even for an invalid selection.
	if !named {
		if err := observation.StreamNames(); err != nil {
			return false, err
		}
	}
	q, selectionErr := history.NewHistoryQualifier(ctx, selection)
	read := func(string, []byte) disk.RecordStep { return nil }
	if selectionErr == nil {
		read = q.Read
	}
	stamps, err := observation.StreamRecords(read, selectionErr)
	if err != nil {
		return false, err
	}
	unknown, err = q.Finish()
	if err != nil {
		return false, err
	}
	if qualified != nil {
		qualified()
	}
	if observation.Confirm(stamps) != nil || ctx.Err() != nil {
		return unknown, fault.Unavailable()
	}
	r.unsettled = make(map[string]time.Time, len(q.UnsettledWrites))
	for _, key := range q.UnsettledWrites {
		at := stamps[key].Mtime
		r.unsettled[key] = time.Unix(at.Unix())
	}
	return unknown, nil
}

// setAsideStages clears the journal of the stage files a killed writer left, so
// that a fresh start can read it. The caller holds the repository, and with it
// the writer lock: no write is under way, so every stage file is a dead one.
// Its bytes are never read, published or merged: the published record stays the
// only truth. What this cannot recognize it leaves for the inspection to
// refuse; an error means a move was refused or is not confirmed. named says that
// every name was listed and each is a record's, so that the inspection under the
// same lock does not list them again for their names.
func (r *Repo) setAsideStages(ctx context.Context) (named bool, err error) {
	d, ok := r.disk.(*disk.Disk)
	if !ok || r.ready(ctx) != nil {
		return false, nil
	}
	if err := d.AdoptEarlierAside(ctx); err != nil {
		return false, err
	}
	found, named := d.Leftovers(ctx)
	if len(found) == 0 {
		return named, nil
	}
	return false, d.SetAside(found)
}

// freshHistory sets the stage files aside and qualifies what is left, under one
// hold of the writer.
func (r *Repo) freshHistory(ctx context.Context, selection SettledSelection) (bool, error) {
	if r == nil || ctx == nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, fault.Unavailable())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	named, err := r.setAsideStages(ctx)
	if err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, fault.SettledRefusal(), err)
	}
	unknown, err := r.qualifyHistoryLocked(ctx, selection, named, nil)
	if err != nil {
		return false, errors.Join(errProcessSafetyUnconfirmed, err)
	}
	return unknown, nil
}
