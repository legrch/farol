package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (s *owner) load(ctx context.Context) (delivery.Snapshot, error) {
	snapshot, err := s.store.LoadDelivery(ctx)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return delivery.Snapshot{}, err
	}
	if snapshot.Revision == 0 || snapshot.Revision >= mutation.MaxSafeInteger || !snapshot.Current.Valid() || !snapshot.Current.Same(s.identity) || snapshot.Pending != nil && (!snapshot.Pending.Valid() || !s.owns(*snapshot.Pending)) {
		return delivery.Snapshot{}, errInvalid
	}
	s.note(snapshot)
	return snapshot.Clone(), nil
}

func (s *owner) save(ctx context.Context, expected delivery.Snapshot, next *delivery.Pending, invalidate bool) error {
	if err := live(ctx); err != nil {
		return err
	}
	out, err := s.store.SaveDelivery(ctx, delivery.Change{
		Expected:               expected.Clone(),
		Next:                   next.Clone(),
		InvalidateVerification: invalidate,
	})
	if err == nil && out.Written == document.NotWritten && out.Readback == nil {
		return errNotWritten
	}
	if err != nil || ctx.Err() != nil || out.Written != document.Committed || out.Readback == nil || !out.Readback.Same(expected.After(next, invalidate, out.Readback)) {
		s.publicationFence = true
		return errFenced
	}
	return nil
}

// Invalidation belongs to this policy; the existing writer performs only the
// requested mechanical projection. A refusal produces no delivery receipt.
func (s *owner) invalidate(ctx context.Context, pending delivery.Pending) error {
	if s.retired {
		return errEffectUnsettled
	}
	if s.publicationFence {
		return errFenced
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !snapshot.Pending.Same(&pending) {
		return errConflict
	}
	if snapshot.VerificationInvalidated {
		return nil
	}
	return s.save(ctx, snapshot, &pending, true)
}

// note keeps what a load shows of the folders of the uncertain attempts. Each is
// remembered for itself: the check of one says nothing about another, and what a
// later change makes of a check does not undo that it passed. A load that names no
// folders at all says nothing about them.
func (s *owner) note(snapshot delivery.Snapshot) {
	if snapshot.Folders == nil {
		return
	}
	for _, a := range s.attempts {
		if !a.uncertain || a.receipt == nil || !a.receipt.acknowledged {
			continue
		}
		at, approved := snapshot.Folders[a.binding.WorkspaceID]
		a.over = a.over || !approved || at != "" && at != a.checkedAt
	}
}

func (s *owner) owns(p delivery.Pending) bool {
	return p.ProfileID == s.identity.ProfileID
}
