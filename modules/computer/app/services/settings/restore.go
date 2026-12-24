package settings

import (
	"context"
	"slices"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// An approval that a write withdrew and did not publish is owed. The next
// successful reading of the file publishes it (Restore), unless that would give
// back a right that a refused write was to take away. Then it is held back: no
// publication gives that right again until the owner writes (ByOwner).

// How long after a volume took no write as large as a publication, or a Stop
// restricted, it is asked again.
const roomRetry = 30 * time.Second

// owe records that a write withdrew the approval and published none, whatever
// ended it, and keeps what it asked for where that takes something away from the
// document before it. A publication that was asked used the withdrawal up, a
// withdrawal that failed gave no publisher, and a lost writer publishes
// nothing. The caller holds the turn.
func (s *Service) owe(publisher peer.DocumentPublisher, before, candidate *document.Object) {
	if publisher == nil || !s.withdrawn {
		return
	}
	s.keep(before, candidate)
}

// keep is owe for a write that is known to have published nothing.
func (s *Service) keep(before, candidate *document.Object) {
	if !settings.Covers(candidate, before) {
		s.asked = append(s.asked, candidate)
	}
	s.mu.lock()
	s.owed, s.heldBack = true, false
	s.mu.unlock()
}

// covered reports that publishing saved gives back nothing that a refused write
// was to take away. The caller holds the turn.
func (s *Service) covered(saved *document.Object) bool {
	return !slices.ContainsFunc(s.asked, func(asked *document.Object) bool { return !settings.Covers(asked, saved) })
}

type ownerKey struct{}

// ByOwner marks the context of a change the owner makes. The file it writes is
// what they last confirmed, so its write ends what is held back.
func ByOwner(ctx context.Context) context.Context { return context.WithValue(ctx, ownerKey{}, true) }

func byOwner(ctx context.Context) bool { return ctx.Value(ownerKey{}) != nil }

// confirms reports a write of the owner while an approval is unpublished: it
// publishes also where it changes nothing served.
func (s *Service) confirms(ctx context.Context) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.owed && byOwner(ctx)
}

// owes reports an owed publication that may be tried now.
func (s *Service) owes() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.due()
}

// due is owes for a caller that holds mu.
func (s *Service) due() bool {
	return s.owed && !s.heldBack && !s.fenced && !s.quiet && !s.stopped && (s.retry.IsZero() || !s.deps.Now().Before(s.retry))
}

// RestoreCommand publishes the approval that a write left unpublished.
type RestoreCommand struct{}

// RestoreResult is its answer: done where nothing is due. Owed says that an
// approval is still unpublished after it.
type RestoreResult struct {
	Outcome
	Owed bool
}

// Restore reads the document again after a write that left the approval
// unpublished and publishes what that reading shows. Nothing is served or
// written before the file was read, and where nothing is due nothing is asked.
func (s *Service) Restore(ctx context.Context, _ RestoreCommand) (*RestoreResult, error) {
	outcome := s.restore(ctx)
	s.mu.lock()
	defer s.mu.unlock()
	return &RestoreResult{Outcome: outcome, Owed: s.owed}, nil
}

// later puts the next try off.
func (s *Service) later() {
	s.mu.lock()
	defer s.mu.unlock()
	s.retry = s.deps.Now().Add(roomRetry)
}

// restore is Restore's one try.
func (s *Service) restore(ctx context.Context) Outcome {
	if !s.owes() {
		return s.done()
	}
	if s.deps.Hold == nil {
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
	if saved, err := s.deps.Documents.Load(); err != nil || saved == nil {
		return s.refused(codeReadFailed)
	}
	// A publication that the volume does not take ends publishing until a
	// restart, so none is tried then: it stays owed, and nothing is adopted.
	if s.deps.Documents.Room() != nil {
		s.later()
		return s.refused(codeWriteFailed)
	}
	// The authority is taken before the turn, as every change takes them.
	release, held := s.deps.Hold(ctx)
	if !held {
		return s.refused(codeAuthority)
	}
	defer release()
	s.turn.lock()
	defer s.turn.unlock()
	// Another publication may have been made while the turn was waited for.
	if !s.owes() {
		return s.done()
	}
	if !s.again() {
		return s.refused(codeReadFailed)
	}
	// The file as it was would give back what a refused write was to take away:
	// the approval stays unpublished.
	withheld := !s.covered(s.floored(s.current()))
	// Otherwise one attempt: whatever becomes of it is not owed, so no asking
	// repeats it.
	s.mu.lock()
	s.owed, s.heldBack = withheld, withheld
	s.mu.unlock()
	if withheld {
		return s.done()
	}
	// A serving call that ends with its caller reads as a failed one, which is
	// never made again: it has its own limit instead.
	bounded, done := s.deps.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	return s.serve(bounded)
}

// StartRestoreCommand asks for a Restore that the caller does not wait for.
type StartRestoreCommand struct{}

// StartRestoreResult says nothing: what comes of it is shown.
type StartRestoreResult struct{}

// StartRestore runs Restore beside a caller that may not wait for the disk, the
// turn or the publication. One is under way at a time, and StopRestores joins it.
func (s *Service) StartRestore(ctx context.Context, _ StartRestoreCommand) (*StartRestoreResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.restoring != nil || !s.due() {
		return &StartRestoreResult{}, nil
	}
	over := make(chan struct{})
	s.restoring = over
	go func() {
		defer func() {
			s.mu.lock()
			s.restoring = nil
			s.mu.unlock()
			close(over)
		}()
		_, _ = s.Restore(context.WithoutCancel(ctx), RestoreCommand{})
	}()
	return &StartRestoreResult{}, nil
}

// StopRestoresCommand ends the restoring, for a runtime that retires or closes.
type StopRestoresCommand struct{}

// StopRestoresResult says that none is under way.
type StopRestoresResult struct{}

// StopRestores refuses every later Restore and joins the one under way, so that
// none publishes once it returned. Ending ctx ends the waiting, not the refusal.
func (s *Service) StopRestores(ctx context.Context, _ StopRestoresCommand) (*StopRestoresResult, error) {
	s.mu.lock()
	s.stopped = true
	over := s.restoring
	s.mu.unlock()
	if over != nil {
		select {
		case <-over:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &StopRestoresResult{}, nil
}
