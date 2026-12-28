package settings

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The pending delivery of a guarded edit reads and replaces one slot of the
// document over this writer. A caller's deadline is its context.

// ReadQuery reads the slot of a composition.
type ReadQuery struct{ Scope settings.Scope }

// ReadResult is ok, unavailable or unsupported.
type ReadResult struct {
	Status string
	Slot   settings.Slot
	// Folders is every approved folder with when it last passed its check.
	Folders map[string]string
}

// Read answers the slot only while the file still holds what is current.
func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	unavailable := &ReadResult{Status: "unavailable"}
	if !s.readable() {
		return unavailable, nil
	}
	current := s.current()
	if s.lost() || current == nil || ctx.Err() != nil {
		return unavailable, nil
	}
	saved, err := s.deps.Documents.Load()
	// A loss is marked without a turn, so it can arrive during the reading.
	if err != nil || ctx.Err() != nil || saved == nil || !document.Same(saved, current) || s.unmoved(current) != nil {
		return unavailable, nil
	}
	slot, err := settings.Project(current, query.Scope)
	switch {
	case s.unmoved(current) != nil:
		return unavailable, nil
	case err != nil:
		return &ReadResult{Status: "unsupported"}, nil
	}
	return &ReadResult{Status: "ok", Slot: slot, Folders: settings.FolderChecks(current)}, nil
}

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

func publication(p settings.DocumentPublication) *ReplaceResult {
	return &ReplaceResult{Publication: p}
}

// Replace writes the slot: the lease of a new edit, the withdrawal of a moved
// approval, the conditional write, the publication.
func (s *Service) Replace(ctx context.Context, command ReplaceCommand) (*ReplaceResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	defer s.judge()
	return s.replace(ctx, command), nil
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
		if publisher != nil && s.covered(written.Document) {
			s.drop(written.Document)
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

// How long the one withdrawal of a lost writer may take.
const withdrawalLimit = 10 * time.Second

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

// CutCommand fences the writer after a lost acknowledgement.
type CutCommand struct{}

// CutResult is done once the approval is known to be withdrawn.
type CutResult struct{ Outcome }

// Cut fences even when a lower write had already returned. The loss is marked
// at once, before the turn that withdraws the approval.
func (s *Service) Cut(ctx context.Context, _ CutCommand) (*CutResult, error) {
	s.lose()
	s.turn.lock()
	defer s.turn.unlock()
	if err := s.fence(ctx); err != nil {
		return &CutResult{s.unknown(codeWriteFailed)}, nil
	}
	return &CutResult{s.done()}, nil
}
