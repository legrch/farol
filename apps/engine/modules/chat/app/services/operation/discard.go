package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// DiscardCommand gives up a preview.
type DiscardCommand struct {
	Journal operation.Journal
	ID      string
}

type DiscardResult struct{ Record operation.Record }

// Discard ends a preview that was never sent.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Discard(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &DiscardResult{record}, nil
}
