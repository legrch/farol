package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// AcknowledgeCommand says that a retained result was delivered.
type AcknowledgeCommand struct {
	ID string
}

type AcknowledgeResult struct {
	Record operation.Record
}

// Acknowledge ends an operation. It takes no lease.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	record, err := s.parts.Ledger.Acknowledge(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{record}, nil
}
