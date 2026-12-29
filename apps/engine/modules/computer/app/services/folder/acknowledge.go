package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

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
