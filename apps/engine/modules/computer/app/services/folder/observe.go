package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// ObserveCommand asks what became of the undelivered edit.
type ObserveCommand struct {
	OperationID string
}

// ObserveResult is its answer.
type ObserveResult struct {
	connector.Outcome
	Mutation *folder.Mutation
	// Offered is as in ApplyResult.
	Offered string
	// Historical says the answer is from the desktop's own journal.
	Historical bool
}

// Observe reads the original edit and may mark an uncertain historical write.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	held, code := s.undelivered(ctx, s.deps.Facts(), cmd.OperationID)
	if code != "" {
		return &ObserveResult{Outcome: connector.Declined(code)}, nil
	}
	if held.Backend == "" {
		return s.historical(ctx, held), nil
	}
	offer, err := s.deps.Edits.Observe(ctx, held)
	switch {
	case errors.Is(err, capability.EditUnsent):
		return &ObserveResult{Outcome: connector.Declined(folder.CodeResultPending)}, nil
	case err != nil || offer == nil:
		return &ObserveResult{Outcome: connector.Uncertain(folder.CodeMutationUnknown)}, nil
	}
	outcome, mutation, offered := s.delivered(*offer, true)
	return &ObserveResult{Outcome: outcome, Mutation: mutation, Offered: offered}, nil
}

// historical answers from the desktop's own journal. A record that is only
// prepared or unknown is offered once the Computer carries the mark of an edit
// that may have taken effect.
func (s *Service) historical(ctx context.Context, held delivery.Pending) *ObserveResult {
	answer := func(outcome connector.Outcome) *ObserveResult {
		result := &ObserveResult{Outcome: outcome, Historical: true}
		if ctx.Err() == nil && outcome.Code != folder.CodeResultPending {
			result.Offered = held.OperationID
		}
		return result
	}
	// A request that has ended reads and marks nothing.
	if ctx.Err() != nil {
		return answer(connector.Declined(folder.CodeResultPending))
	}
	found, err := s.deps.Journal.Read(ctx, held)
	switch {
	case err != nil:
		return answer(connector.Uncertain(folder.CodeMutationUnknown))
	case found == nil:
		return answer(connector.Outcome{Status: connector.RecordDone, Code: folder.CodeNotAdmitted})
	case found.Phase == "completed" && found.Written != nil:
		result := answer(connector.Succeeded())
		result.Mutation = &folder.Mutation{OperationID: held.OperationID, WorkspaceID: held.WorkspaceID, Receipt: *found.Written,
			ResultRetention: "durable", Redelivered: true}
		return result
	case found.Phase == "failed":
		return answer(connector.Outcome{Status: connector.RecordDone, Code: folder.Mutations.Code(found.Failure)})
	case folder.Unsettled(found.Phase):
		return answer(s.uncertain(ctx, held.WorkspaceID))
	}
	return answer(connector.Uncertain(folder.CodeMutationUnknown))
}

// uncertain offers the outcome of an edit that may have taken effect only once
// the mark stands: an acknowledgement takes the record of the edit away.
func (s *Service) uncertain(ctx context.Context, workspaceID string) connector.Outcome {
	kept, cancel := s.kept(ctx)
	defer cancel()
	if marked, _ := s.marked(kept, workspaceID); marked {
		return connector.Uncertain(folder.CodeMutationUnknown)
	}
	written := s.deps.Records.Record(kept, request.Uncertain(workspaceID))
	// An uncertain write is settled by what the document then reads.
	marked, shown := s.marked(kept, workspaceID)
	switch {
	case written.Status == connector.RecordDone || marked:
		return connector.Uncertain(folder.CodeMutationUnknown)
	case written.Status == connector.RecordUnknown && !shown:
		return connector.Uncertain(folder.CodeResultPending)
	}
	return connector.Declined(folder.CodeResultPending)
}
