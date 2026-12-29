package operation

import (
	"context"
	"time"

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
	record, _, err := s.apply(ctx, cmd.ID, change{
		leased: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Prepare(held, found, cmd.ID, cmd.Kind, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &PrepareResult{record}, nil
}
