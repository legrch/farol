package settings

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Restored is the answer of a restore: done where nothing is due. Owed says that
// an approval is still unpublished after it.
type Restored struct {
	Outcome
	Owed bool
}

// Restore reads the document again after a write that left the approval
// unpublished and publishes what that reading shows. Nothing is served or
// written before the file was read, and where nothing is due nothing is asked.
func (s *Capability) Restore(ctx context.Context) *Restored {
	outcome := s.restore(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	return &Restored{
		Outcome: outcome,
		Owed:    s.owed,
	}
}

// An approval that a write withdrew and did not publish is owed. The next
// successful reading of the file publishes it (Restore), unless that would give
// back a right that a refused write was to take away. Then it is held back: no
// publication gives that right again until the owner's change is saved or he
// keeps what is saved (request.Change.Keep). See held.go.

// owe records that a write withdrew the approval and published none, whatever
// ended it, and keeps what it asked for where that takes something away from the
// document before it. A publication that was asked used the withdrawal up, a
// withdrawal that failed gave no publisher, and a lost writer publishes
// nothing. The caller holds the turn.
func (s *Capability) owe(ctx context.Context, publisher peerport.DocumentPublisher, before, candidate *document.Object) {
	if publisher == nil || !s.withdrawn {
		return
	}
	s.keep(ctx, before, candidate)
}

// keep is owe for a write that is known to have published nothing.
func (s *Capability) keep(ctx context.Context, before, candidate *document.Object) {
	if settings.TakesAway(before, candidate) {
		s.reduce(ctx, before, candidate)
	}
	s.mu.Lock()
	s.owed, s.heldBack = true, false
	s.mu.Unlock()
}

// refrain holds what a change of the owner was to take away that is not known as
// saved and published, over a writer that serves nothing any more. Nothing is
// published before that change is settled. A record that Farol makes itself, such
// as that of an edit, is no such change. The caller holds the turn.
func (s *Capability) refrain(ctx context.Context, before, candidate *document.Object) {
	if !byOwner(ctx) || !settings.TakesAway(before, candidate) {
		return
	}
	s.reduce(ctx, before, candidate)
	s.mu.Lock()
	s.owed, s.heldBack = true, true
	s.mu.Unlock()
}

// owes reports an owed publication that may be tried now.
func (s *Capability) owes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.due()
}

// later puts the next try off.
func (s *Capability) later() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retry = s.deps.Now().Add(roomRetry)
}

// heldOver keeps the approval back where the file would give back what a refused
// write was to take away. Only a publication needs the authority, so this is
// judged without it: a change of the owner waits for the turn and is not refused.
func (s *Capability) heldOver(ctx context.Context, saved *document.Object) bool {
	defer s.enter(context.WithoutCancel(ctx))()
	if !s.owes() || s.asked.Covered(s.floored(saved)) || !s.reloadDocument(ctx) {
		return false
	}
	s.settleMark()
	if s.asked.Covered(s.floored(s.current())) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owed, s.heldBack = true, true
	return true
}

// restore is Restore's one try.
func (s *Capability) restore(ctx context.Context) Outcome {
	if !s.owes() {
		return s.done()
	}
	if s.deps.Reservation == nil {
		return s.refused(codeAuthority)
	}
	// A Stop that restricts has every publication refused for as long as it
	// lasts, and trying one shows a new state, which a window answers by asking
	// again. It is paced as a volume without room is, which is not written
	// meanwhile.
	if s.restricted(ctx) {
		s.later()
		return s.refused(codeAuthority)
	}
	// The file and the volume are asked first, outside the authority, so that no
	// command of the owner is refused while a disk is slow or full.
	saved, err := s.deps.Documents.LoadDocument()
	if err != nil || saved == nil {
		return s.refused(codeReadFailed)
	}
	// A publication that the volume does not take ends publishing until a
	// restart, so none is tried then: it stays owed, and nothing is adopted.
	if s.deps.Documents.CheckRoom() != nil {
		s.later()
		return s.refused(codeWriteFailed)
	}
	if s.heldOver(ctx, saved) {
		return s.done()
	}
	// The authority is taken before the turn, as every change takes them.
	release := s.deps.Reservation.HoldSettled(ctx)
	if release == nil {
		return s.refused(codeAuthority)
	}
	defer release()
	defer s.enter(context.WithoutCancel(ctx))()
	// Another publication may have been made while the turn was waited for.
	if !s.owes() {
		return s.done()
	}
	if !s.reloadDocument(ctx) {
		return s.refused(codeReadFailed)
	}
	defer s.judge()
	// What the file shows as saved is held no longer. Otherwise it would give back
	// what a refused write was to take away: the approval stays unpublished.
	s.settleMark()
	withheld := !s.asked.Covered(s.floored(s.current()))
	// Otherwise one attempt: whatever becomes of it is not owed, so no asking
	// repeats it.
	s.mu.Lock()
	s.owed, s.heldBack = withheld, withheld
	s.mu.Unlock()
	if withheld {
		return s.done()
	}
	// A serving call that ends with its caller reads as a failed one, which is
	// never made again: it has its own limit instead.
	bounded, done := s.deps.Deadlines.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	return s.serve(bounded)
}
