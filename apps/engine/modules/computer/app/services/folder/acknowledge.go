package folder

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// AcknowledgeFolderCommand says the owner saw the outcome.
type AcknowledgeFolderCommand struct {
	OperationID string
}

// AcknowledgeFolderResult is its answer.
type AcknowledgeFolderResult struct {
	connector.Outcome
}

// AcknowledgeFolder clears the pending edit. An edit of the current owner is cleared
// only over the outcome this process offered for it, and a historical one that
// may have taken effect only while the Computer carries its mark.
func (s *Service) AcknowledgeFolder(ctx context.Context, cmd AcknowledgeFolderCommand) (*AcknowledgeFolderResult, error) {
	held, code := s.undelivered(ctx, cmd.OperationID)
	if code != "" {
		return &AcknowledgeFolderResult{connector.Declined(code)}, nil
	}
	// A request that has ended clears nothing.
	if ctx.Err() != nil {
		return &AcknowledgeFolderResult{connector.Declined(folder.CodeResultPending)}, nil
	}
	if held.Backend == "" {
		record, err := s.deps.Journal.Read(ctx, held)
		// A request that ended during the read clears nothing either. A record
		// that cannot be read is cleared as the desktop cleared it.
		if ctx.Err() != nil {
			return &AcknowledgeFolderResult{connector.Declined(folder.CodeResultPending)}, nil
		}
		if err == nil && record != nil && folder.Unsettled(record.Phase) {
			if marked, _ := s.marked(ctx, held.WorkspaceID); !marked {
				return &AcknowledgeFolderResult{connector.Declined(folder.CodeResultPending)}, nil
			}
		}
		kept, cancel := s.kept(ctx)
		defer cancel()
		return &AcknowledgeFolderResult{s.deps.Records.Clear(kept, held.OperationID).Outcome()}, nil
	}
	s.mu.Lock()
	receipt, offered := s.receipts[held.OperationID]
	s.mu.Unlock()
	if !offered {
		return &AcknowledgeFolderResult{connector.Uncertain(folder.CodeMutationUnknown)}, nil
	}
	switch err := s.deps.Edits.Acknowledge(ctx, receipt); {
	case errors.Is(err, capabilityport.EditUnsent):
		return &AcknowledgeFolderResult{connector.Declined(folder.CodeResultPending)}, nil
	case err != nil:
		return &AcknowledgeFolderResult{connector.Uncertain(folder.CodeMutationUnknown)}, nil
	}
	s.mu.Lock()
	delete(s.receipts, held.OperationID)
	s.mu.Unlock()
	return &AcknowledgeFolderResult{connector.Succeeded()}, nil
}
