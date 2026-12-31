package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// undelivered is the pending edit an operation names, with the refusal where it
// may not be asked about.
func (s *Service) undelivered(ctx context.Context, facts rules.Facts, operationID string) (rules.Pending, string) {
	s.mu.lock()
	busy := s.busy(facts)
	s.mu.unlock()
	if busy {
		return rules.Pending{}, rules.CodeInProgress
	}
	if _, shown := s.state(ctx); !shown {
		return rules.Pending{}, rules.CodeUnavailable
	}
	held, found := s.pending(ctx)
	if !found || held.OperationID != operationID {
		return rules.Pending{}, rules.CodeNotPending
	}
	return held, ""
}

// marked reports that nothing is left to mark for an edit in this folder: the
// Computer carries the mark, or the folder is no longer approved, and removing
// it ended what the mark ends. The rule of the mark refuses such a folder, so
// waiting for it would keep the record for good. shown is false where no
// document can be read, and marked with it.
func (s *Service) marked(ctx context.Context, workspaceID string) (marked, shown bool) {
	state, shown := s.state(ctx)
	return shown && (state.Step.OutcomeUnknown || state.Folder(workspaceID) == nil), shown
}
