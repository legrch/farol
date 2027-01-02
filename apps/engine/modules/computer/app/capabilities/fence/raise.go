package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Raise fences execution for one operation. An unknown outcome counts as
// raised. The wait for the right to raise ends with the caller's context, as
// nothing is written yet; from then on the work is finished whatever the caller
// does.
func (s *Capability) Raise(ctx context.Context, operation fence.Operation) (err error) {
	mutation, err := s.files.LockMutation(ctx, s.patience)
	if err != nil {
		return fence.Refused(err)
	}
	defer func() { err = released(err, mutation) }()
	ctx = context.WithoutCancel(ctx)
	record := fence.Record{
		Operation: operation,
		RaisedAt:  s.now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if !record.Valid() {
		return domain.ErrFenceRecord
	}
	lock, err := s.exclusive(ctx, domain.ErrFenceActive)
	if err != nil {
		return err
	}
	defer func() { err = released(err, lock) }()
	entries, err := s.files.ListEntries()
	if err != nil {
		return fence.Refused(err)
	}
	for _, name := range entries.Names {
		if fence.Marked(name) {
			return domain.ErrFenceShell
		}
	}
	return fence.Refused(s.files.WriteRecord(record))
}
