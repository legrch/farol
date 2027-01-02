package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// AcknowledgeOperationCommand says that a retained result was delivered.
type AcknowledgeOperationCommand struct {
	ID string
}

type AcknowledgeOperationResult struct {
	Record operation.Record
}

// AcknowledgeOperation ends an operation. It takes no lease.
func (s *Service) AcknowledgeOperation(ctx context.Context, cmd AcknowledgeOperationCommand) (*AcknowledgeOperationResult, error) {
	record, err := s.parts.Ledger.Acknowledge(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}
	return &AcknowledgeOperationResult{record}, nil
}
