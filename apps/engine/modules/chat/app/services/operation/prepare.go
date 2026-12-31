package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// PrepareCommand admits a preview.
type PrepareCommand struct {
	ID   string
	Kind operation.Kind
}

type PrepareResult struct{ Record operation.Record }

// Prepare records that a preview may be sent.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	record, err := s.parts.Ledger.Prepare(ctx, cmd.ID, cmd.Kind)
	if err != nil {
		return nil, err
	}
	return &PrepareResult{record}, nil
}
