package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RetainCommand hands over how an operation ended. BeforeDispatch says that it
// stopped before its intent, so nothing was sent.
type RetainCommand struct {
	ID             string
	Result         operation.Result
	BeforeDispatch bool
}

type RetainResult struct{ Record operation.Record }

// Retain completes an admitted intent without taking another lease.
func (s *Service) Retain(ctx context.Context, cmd RetainCommand) (*RetainResult, error) {
	record, err := s.parts.Ledger.Retain(ctx, cmd.ID, cmd.Result, cmd.BeforeDispatch)
	if err != nil {
		return nil, err
	}
	return &RetainResult{record}, nil
}
