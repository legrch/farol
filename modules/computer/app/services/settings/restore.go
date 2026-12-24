package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
)

// An approval that a write withdrew and did not publish is owed. The next
// successful reading of the file publishes it (Restore).

// How long after a volume took no write as large as a publication it is asked
// again.
const roomRetry = 30 * time.Second

// owe records that a write withdrew the approval and published none, whatever
// ended it. A publication that was asked used the withdrawal up, a withdrawal
// that failed gave no publisher, and a lost writer publishes nothing. The
// caller holds the turn.
func (s *Service) owe(publisher peer.DocumentPublisher) {
	if publisher == nil || !s.withdrawn {
		return
	}
	s.mu.lock()
	s.owed = true
	s.mu.unlock()
}

// owes reports an owed publication that may be tried now.
func (s *Service) owes() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.due()
}

// due is owes for a caller that holds mu.
func (s *Service) due() bool {
	return s.owed && !s.fenced && !s.quiet && !s.stopped && (s.retry.IsZero() || !s.deps.Now().Before(s.retry))
}

// RestoreCommand publishes the approval that a write left unpublished.
type RestoreCommand struct{}

// RestoreResult is its answer: done where nothing is due.
type RestoreResult struct{ Outcome }

// Restore reads the document again after a write that left the approval
// unpublished and publishes what that reading shows. Nothing is served or
// written before the file was read, and where nothing is due nothing is asked.
func (s *Service) Restore(ctx context.Context, _ RestoreCommand) (*RestoreResult, error) {
	if !s.owes() {
		return &RestoreResult{s.done()}, nil
	}
	if s.deps.Hold == nil {
		return &RestoreResult{s.refused(codeAuthority)}, nil
	}
	// The file and the volume are asked first, outside the authority, so that no
	// command of the owner is refused while a disk is slow or full.
	if saved, err := s.deps.Documents.Load(); err != nil || saved == nil {
		return &RestoreResult{s.refused(codeReadFailed)}, nil
	}
	// A publication that the volume does not take ends publishing until a
	// restart, so none is tried then: it stays owed, and nothing is adopted.
	if s.deps.Documents.Room() != nil {
		s.mu.lock()
		s.retry = s.deps.Now().Add(roomRetry)
		s.mu.unlock()
		return &RestoreResult{s.refused(codeWriteFailed)}, nil
	}
	// The authority is taken before the turn, as every change takes them.
	release, held := s.deps.Hold(ctx)
	if !held {
		return &RestoreResult{s.refused(codeAuthority)}, nil
	}
	defer release()
	s.turn.lock()
	defer s.turn.unlock()
	// Another publication may have been made while the turn was waited for.
	if !s.owes() {
		return &RestoreResult{s.done()}, nil
	}
	if !s.again() {
		return &RestoreResult{s.refused(codeReadFailed)}, nil
	}
	// One attempt: whatever becomes of it is not owed, so no asking repeats it.
	s.mu.lock()
	s.owed = false
	s.mu.unlock()
	// A serving call that ends with its caller reads as a failed one, which is
	// never made again: it has its own limit instead.
	bounded, done := s.deps.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	return &RestoreResult{s.serve(bounded)}, nil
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
