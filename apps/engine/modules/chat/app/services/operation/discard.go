package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// DiscardCommand gives up a preview.
type DiscardCommand struct {
	ID string
}

type DiscardResult struct{ Record operation.Record }

// Discard ends a preview that was never sent.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	record, err := s.parts.Ledger.Discard(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}
	return &DiscardResult{record}, nil
}
