package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// AcknowledgeCommand says that a retained result was delivered.
type AcknowledgeCommand struct {
	Journal operation.Journal
	ID      string
}

type AcknowledgeResult struct{ Record operation.Record }

// Acknowledge ends an operation. That of a deep test takes the lease; the shared
// journal's takes none.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	var observed operation.Record
	if !cmd.Journal.Deep() {
		current, err := s.delivery(ctx, cmd.ID)
		if err != nil {
			return nil, err
		}
		if current.Found && current.Record.Phase == operation.Retained && current.Record.HasResult {
			observed = current.Record
			if err := s.observe(ctx, observed); err != nil {
				return nil, err
			}
		}
	}
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal, leased: cmd.Journal.Deep(),
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			// A reset or replacement may have run while Computer answered.
			if !cmd.Journal.Deep() && found && held.Phase == operation.Retained && held.ID == cmd.ID && durable(held) != durable(observed) {
				return operation.Record{}, false, operation.ErrConflict
			}
			return operation.Acknowledge(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{record}, nil
}

// delivery checks the same admission as apply before asking for a settings change.
func (s *Service) delivery(ctx context.Context, id string) (*ReadResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if !operation.Identifier(id) {
		return nil, operation.ErrValue
	}
	if !s.shared.writable {
		return nil, ErrUnavailable
	}
	held, found, err := s.parts.Records.Load(ctx, operation.Journal{})
	if err != nil {
		return nil, unread(err)
	}
	if found && held.ID != id {
		return nil, operation.ErrNotFound
	}
	return &ReadResult{Record: held, Found: found}, nil
}
