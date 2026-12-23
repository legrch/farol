package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/chat/domain/operation"
)

// AcknowledgeCommand says that a retained result was delivered.
type AcknowledgeCommand struct {
	Journal operation.Journal
	ID      string
}

type AcknowledgeResult struct{ Record operation.Record }

// Acknowledge ends an operation. That of a deep test takes the lease, as the
// TypeScript owner does; the shared journal's takes none.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal, leased: cmd.Journal.Deep(),
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Acknowledge(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{record}, nil
}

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
