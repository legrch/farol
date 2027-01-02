package folder

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// ObserveFolderCommand asks what became of the undelivered edit.
type ObserveFolderCommand struct {
	OperationID string
}

// ObserveFolderResult is its answer.
type ObserveFolderResult struct {
	connector.Outcome
	Mutation *folder.Mutation
	// Offered is the operation offered for acknowledgement.
	Offered string
	// Historical says the answer is from the desktop's own journal.
	Historical bool
}

// ObserveFolder reads the original edit and may mark an uncertain historical write.
func (s *Service) ObserveFolder(ctx context.Context, cmd ObserveFolderCommand) (*ObserveFolderResult, error) {
	held, code := s.undelivered(ctx, cmd.OperationID)
	if code != "" {
		return &ObserveFolderResult{Outcome: connector.Declined(code)}, nil
	}
	if held.Backend == "" {
		return s.historical(ctx, held), nil
	}
	offer, err := s.deps.Edits.Observe(ctx, held)
	switch {
	case errors.Is(err, capabilityport.EditUnsent):
		return &ObserveFolderResult{Outcome: connector.Declined(folder.CodeResultPending)}, nil
	case err != nil || offer == nil:
		return &ObserveFolderResult{Outcome: connector.Uncertain(folder.CodeMutationUnknown)}, nil
	}
	outcome, mutation, offered := s.delivered(*offer)
	return &ObserveFolderResult{
		Outcome:  outcome,
		Mutation: mutation,
		Offered:  offered,
	}, nil
}

// historical answers from the desktop's own journal. A record that is only
// prepared or unknown is offered once the Computer carries the mark of an edit
// that may have taken effect. A request that has ended is told that the result
// still waits, so that the owner can ask again.
func (s *Service) historical(ctx context.Context, held delivery.Pending) *ObserveFolderResult {
	waits := &ObserveFolderResult{
		Outcome:    connector.Declined(folder.CodeResultPending),
		Historical: true,
	}
	// A request that has ended reads and marks nothing.
	if ctx.Err() != nil {
		return waits
	}
	result := s.recorded(ctx, held)
	if ctx.Err() != nil {
		return waits
	}
	if result.Code != folder.CodeResultPending {
		result.Offered = held.OperationID
	}
	return result
}

// recorded is the outcome that the journal has of the edit.
func (s *Service) recorded(ctx context.Context, held delivery.Pending) *ObserveFolderResult {
	found, err := s.deps.Journal.Read(ctx, held)
	result := &ObserveFolderResult{
		Outcome:    connector.Uncertain(folder.CodeMutationUnknown),
		Historical: true,
	}
	switch {
	case err != nil:
	case found == nil:
		result.Outcome = connector.Outcome{
			Status: connector.RecordDone,
			Code:   folder.CodeNotAdmitted,
		}
	case found.Phase == "completed" && found.Written != nil:
		result.Outcome = connector.Succeeded()
		result.Mutation = &folder.Mutation{
			OperationID:     held.OperationID,
			WorkspaceID:     held.WorkspaceID,
			Receipt:         *found.Written,
			ResultRetention: "durable",
			Redelivered:     true,
		}
	case found.Phase == "failed":
		result.Outcome = connector.Outcome{
			Status: connector.RecordDone,
			Code:   folder.Mutations.Code(found.Failure),
		}
	case folder.Unsettled(found.Phase):
		result.Outcome = s.uncertain(ctx, held.WorkspaceID)
	}
	return result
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

// delivered is one offered outcome as the owner is shown it, with its receipt
// kept for the acknowledgement.
func (s *Service) delivered(offer capabilityport.FolderOffer) (connector.Outcome, *folder.Mutation, string) {
	if offer.Phase == "" {
		return connector.Uncertain(folder.CodeInProgress), nil, ""
	}
	var offered string
	if offer.Receipt.ID != "" {
		offered = offer.OperationID
		s.mu.Lock()
		s.receipts[offered] = offer.Receipt
		s.mu.Unlock()
	}
	switch {
	case offer.Phase == "completed" && offer.Written != nil:
		return connector.Succeeded(), &folder.Mutation{
			OperationID:     offer.OperationID,
			WorkspaceID:     offer.WorkspaceID,
			Receipt:         *offer.Written,
			ResultRetention: offer.Retention,
			Redelivered:     true,
		}, offered
	case offer.Phase == "completed":
		return connector.Uncertain(folder.CodeMutationUnknown), nil, offered
	}
	// Only a proven failure is settled: any other phase stays unknown under the
	// code the desktop showed for it.
	code := folder.Mutations.Code(offer.Failure)
	if offer.Phase != "failed" || code == folder.CodeMutationUnknown {
		return connector.Uncertain(code), nil, offered
	}
	return connector.Outcome{
		Status: connector.RecordDone,
		Code:   code,
	}, nil, offered
}
