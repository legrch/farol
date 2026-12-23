package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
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
// prepared or unknown is marked on the Computer as an edit that may have taken
// effect, as the desktop marked it.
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
	case found.Phase == "prepared" || found.Phase == "outcome_unknown":
		kept, cancel := s.kept(ctx)
		defer cancel()
		// The answer is unknown whether or not the mark could be written.
		s.deps.Records.MarkUnknown(kept, held.WorkspaceID)
	}
	return answer(unknown(rules.CodeMutationUnknown))
}

// AcknowledgeCommand says the owner saw the outcome.
type AcknowledgeCommand struct {
	Facts       Facts
	OperationID string
}

// AcknowledgeResult is its answer.
type AcknowledgeResult struct{ Outcome }

// Acknowledge clears the pending edit. An edit of the current owner is cleared
// only over the outcome this process offered for it.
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
