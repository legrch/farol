package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// undelivered is the pending edit an operation names, with the refusal where it
// may not be asked about.
func (s *Service) undelivered(ctx context.Context, facts Facts, operationID string) (capability.FolderPending, string) {
	s.mu.lock()
	busy := s.busy(facts)
	s.mu.unlock()
	if busy {
		return capability.FolderPending{}, rules.CodeInProgress
	}
	if _, shown := s.state(ctx); !shown {
		return capability.FolderPending{}, rules.CodeUnavailable
	}
	held, found := s.pending(ctx)
	if !found || held.OperationID != operationID {
		return capability.FolderPending{}, rules.CodeNotPending
	}
	return held, ""
}

// ObserveQuery asks what became of the undelivered edit.
type ObserveQuery struct {
	Facts       Facts
	OperationID string
}

// ObserveResult is its answer.
type ObserveResult struct {
	Outcome
	Mutation *Mutation
	// Historical says the answer is from the desktop's own journal.
	Historical bool
}

// Observe asks the owner of the original edit and sends nothing.
func (s *Service) Observe(ctx context.Context, query ObserveQuery) (*ObserveResult, error) {
	held, code := s.undelivered(ctx, query.Facts, query.OperationID)
	if code != "" {
		return &ObserveResult{Outcome: refused(code)}, nil
	}
	if held.Backend == "" {
		return s.historical(ctx, held), nil
	}
	offer, err := s.deps.Edits.Observe(ctx, held)
	switch {
	case errors.Is(err, capability.EditUnsent):
		return &ObserveResult{Outcome: refused(rules.CodeResultPending)}, nil
	case err != nil || offer == nil:
		return &ObserveResult{Outcome: unknown(rules.CodeMutationUnknown)}, nil
	}
	outcome, mutation := s.delivered(*offer, true)
	return &ObserveResult{Outcome: outcome, Mutation: mutation}, nil
}

// historical answers from the desktop's own journal. A record that is only
// prepared or unknown is offered once the Computer carries the mark of an edit
// that may have taken effect.
func (s *Service) historical(ctx context.Context, held capability.FolderPending) *ObserveResult {
	answer := func(outcome Outcome) *ObserveResult { return &ObserveResult{Outcome: outcome, Historical: true} }
	// A request that has ended reads and marks nothing.
	if ctx.Err() != nil {
		return answer(refused(rules.CodeResultPending))
	}
	found, err := s.deps.Journal.Read(ctx, held)
	switch {
	case err != nil:
		return answer(unknown(rules.CodeMutationUnknown))
	case found == nil:
		return answer(Outcome{Status: Done, Code: rules.CodeNotAdmitted})
	case found.Phase == "completed" && found.Written != nil:
		result := answer(done())
		result.Mutation = &Mutation{OperationID: held.OperationID, WorkspaceID: held.WorkspaceID, FolderWritten: *found.Written,
			ResultRetention: "durable", Redelivered: true}
		return result
	case found.Phase == "failed":
		return answer(Outcome{Status: Done, Code: rules.Mutations.Code(found.Failure)})
	case unsettled(*found):
		return answer(s.uncertain(ctx, held.WorkspaceID))
	}
	return answer(unknown(rules.CodeMutationUnknown))
}

// unsettled is a record of an edit that may have taken effect.
func unsettled(record capability.FolderRecorded) bool {
	return record.Phase == "prepared" || record.Phase == "outcome_unknown"
}

// marked reports that nothing is left to mark for an edit in this folder: the
// Computer carries the mark, or the folder is no longer approved, and removing
// it ended what the mark ends. The rule of the mark refuses such a folder, so
// waiting for it would keep the record for good. shown is false where no
// document can be read, and marked with it.
func (s *Service) marked(ctx context.Context, workspaceID string) (marked, shown bool) {
	state, shown := s.state(ctx)
	return shown && (state.Step.OutcomeUnknown || find(state, workspaceID) == nil), shown
}

// uncertain offers the outcome of an edit that may have taken effect only once
// the mark stands: an acknowledgement takes the record of the edit away.
func (s *Service) uncertain(ctx context.Context, workspaceID string) Outcome {
	kept, cancel := s.kept(ctx)
	defer cancel()
	if marked, _ := s.marked(kept, workspaceID); marked {
		return unknown(rules.CodeMutationUnknown)
	}
	written := s.deps.Records.MarkUnknown(kept, workspaceID)
	// An uncertain write is settled by what the document then reads.
	marked, shown := s.marked(kept, workspaceID)
	switch {
	case written.Status == connector.RecordDone || marked:
		return unknown(rules.CodeMutationUnknown)
	case written.Status == connector.RecordUnknown && !shown:
		return unknown(rules.CodeResultPending)
	}
	return refused(rules.CodeResultPending)
}

// AcknowledgeCommand says the owner saw the outcome.
type AcknowledgeCommand struct {
	Facts       Facts
	OperationID string
}

// AcknowledgeResult is its answer.
type AcknowledgeResult struct{ Outcome }

// Acknowledge clears the pending edit. An edit of the current owner is cleared
// only over the outcome this process offered for it, and a historical one that
// may have taken effect only while the Computer carries its mark.
func (s *Service) Acknowledge(ctx context.Context, command AcknowledgeCommand) (*AcknowledgeResult, error) {
	held, code := s.undelivered(ctx, command.Facts, command.OperationID)
	if code != "" {
		return &AcknowledgeResult{refused(code)}, nil
	}
	// A request that has ended clears nothing.
	if ctx.Err() != nil {
		return &AcknowledgeResult{refused(rules.CodeResultPending)}, nil
	}
	if held.Backend == "" {
		record, err := s.deps.Journal.Read(ctx, held)
		// A request that ended during the read clears nothing either. A record
		// that cannot be read is cleared as the desktop cleared it.
		if ctx.Err() != nil {
			return &AcknowledgeResult{refused(rules.CodeResultPending)}, nil
		}
		if err == nil && record != nil && unsettled(*record) {
			if marked, _ := s.marked(ctx, held.WorkspaceID); !marked {
				return &AcknowledgeResult{refused(rules.CodeResultPending)}, nil
			}
		}
		kept, cancel := s.kept(ctx)
		defer cancel()
		return &AcknowledgeResult{passed(s.deps.Records.ClearEdit(kept, held.OperationID))}, nil
	}
	s.mu.lock()
	receipt, offered := s.receipts[held.OperationID]
	s.mu.unlock()
	if !offered {
		return &AcknowledgeResult{unknown(rules.CodeMutationUnknown)}, nil
	}
	switch err := s.deps.Edits.Acknowledge(ctx, receipt); {
	case errors.Is(err, capability.EditUnsent):
		return &AcknowledgeResult{refused(rules.CodeResultPending)}, nil
	case err != nil:
		return &AcknowledgeResult{unknown(rules.CodeMutationUnknown)}, nil
	}
	s.mu.lock()
	delete(s.receipts, held.OperationID)
	s.mu.unlock()
	return &AcknowledgeResult{done()}, nil
}
