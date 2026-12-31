package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ReplaceCommand replaces the slot over exactly the expected one.
type ReplaceCommand struct {
	Scope    settings.Scope
	Expected settings.Slot
	Next     *settings.Pending
	// Invalidate withdraws the folder verification with the replacement.
	Invalidate bool
}

// ReplaceResult says whether the slot was replaced, and how it reads now.
type ReplaceResult struct {
	Publication settings.DocumentPublication
	Slot        settings.Slot
}

// Replace writes the slot: the lease of a new edit, the withdrawal of a moved
// approval, the conditional write, the publication.
func (s *Service) Replace(ctx context.Context, command ReplaceCommand) (*ReplaceResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	defer s.judge()
	return s.replace(ctx, command), nil
}

func publication(p settings.DocumentPublication) *ReplaceResult {
	return &ReplaceResult{Publication: p}
}

func (s *Service) replace(ctx context.Context, command ReplaceCommand) *ReplaceResult {
	if s.lost() {
		return publication(settings.DocumentUnknown)
	}
	if !s.readable() {
		return publication(settings.DocumentNotWritten)
	}
	original := s.current()
	if original == nil || ctx.Err() != nil {
		return publication(settings.DocumentNotWritten)
	}
	candidate, ok := settings.Replacement(original, command.Scope, command.Expected, command.Next, command.Invalidate)
	if !ok {
		return publication(settings.DocumentNotWritten)
	}
	before := s.floored(original)
	beginning := original.At("computer.pendingEdit") == nil && candidate.At("computer.pendingEdit") != nil
	var lease peer.DocumentLease
	kept, called := false, false
	defer func() {
		if !kept && lease != nil {
			// A hold ends even when its caller has gone.
			lease.Release(context.WithoutCancel(ctx))
		}
	}()
	answer, err := func() (*ReplaceResult, error) {
		if beginning && s.deps.Leases != nil {
			held, err := s.deps.Leases.Acquire(ctx)
			if err != nil {
				return nil, err
			}
			if held == nil {
				return publication(settings.DocumentNotWritten), nil
			}
			lease = held
			if !lease.Verify(ctx) {
				return publication(settings.DocumentNotWritten), nil
			}
		}
		changed, err := s.moves(ctx, original, candidate, original, false)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var publisher peer.DocumentPublisher
		defer func() { s.owe(ctx, publisher, before, candidate) }()
		if changed && s.authority != nil {
			// A withdrawal that failed is not asked again.
			if s.doubted != nil {
				return publication(settings.DocumentNotWritten), nil
			}
			if publisher, err = s.withdraw(ctx); err != nil {
				if refusedByStop(err) {
					s.keep(ctx, before, candidate)
					return publication(settings.DocumentNotWritten), nil
				}
				// The call may have completed: the uncertainty is kept, not retried.
				s.doubt(err)
				return publication(settings.DocumentUnknown), nil
			}
			s.withdrawn = true
		}
		if err := s.unmoved(original); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		called = true
		written := s.deps.Documents.SaveConditional(original, candidate, repo.DocumentFence{
			BeforeWrite: func() error {
				if lease != nil && !lease.Verify(ctx) {
					return errLease
				}
				return s.unmoved(original)
			},
			BeforePublication: func() error {
				return errors.Join(s.unmoved(original), ctx.Err())
			},
		})
		if written.Publication == settings.DocumentNotWritten {
			return publication(settings.DocumentNotWritten), nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if written.Publication != settings.DocumentCommitted || s.lost() {
			return nil, settings.WriteUnknown
		}
		if publisher != nil && s.asked.Covered(written.Document) {
			s.asked = s.asked.After(written.Document)
			s.serving()
			if err := s.publishing(ctx, publisher, written.Document); err != nil {
				if s.unwritten(err) {
					s.adopt(written.Document)
				} else {
					s.distrust(err)
				}
				return publication(settings.DocumentUnknown), nil
			}
		}
		if !s.adopt(written.Document) {
			return nil, settings.WriteUnknown
		}
		if beginning && lease != nil {
			s.hold(candidate.Text("computer.pendingEdit.operationId"), lease)
			kept = true
		}
		if candidate.At("computer.pendingEdit") == nil && original.At("computer.pendingEdit") != nil {
			s.release(ctx, original.Text("computer.pendingEdit.operationId"))
		}
		// The release above takes time, and a lost acknowledgement may have
		// arrived during it.
		if s.lost() {
			return nil, settings.WriteUnknown
		}
		slot, err := settings.Project(written.Document, command.Scope)
		if err != nil {
			return nil, err
		}
		if publisher == nil {
			s.amend(ctx)
		}
		return &ReplaceResult{Publication: settings.DocumentCommitted, Slot: slot}, nil
	}()
	switch {
	case err == nil:
		return answer
	case s.lost():
	case !called:
		return publication(settings.DocumentNotWritten)
	}
	// The fence's own failure is kept with it.
	_ = s.fence(ctx)
	return publication(settings.DocumentUnknown)
}

// fence marks the loss and withdraws the approval once. No publication
// follows: authority stays withdrawn until a supported recovery. The
// withdrawal is owed whatever became of the request that found the loss, so it
// has its own time limit and not the caller's.
func (s *Service) fence(ctx context.Context) error {
	s.lose()
	if s.cut != nil {
		return s.cut.err
	}
	s.cut = &cut{}
	// An unused publication already proves the approval is not served, and the
	// authority must not be asked again.
	if s.withdrawn || s.authority == nil {
		return nil
	}
	owed, done := s.deps.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	if _, err := s.withdraw(owed); err != nil {
		s.cut.err = err
		return err
	}
	s.withdrawn = true
	return nil
}
