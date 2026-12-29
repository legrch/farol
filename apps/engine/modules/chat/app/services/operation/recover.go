package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RecoverCommand reads the journal back at the start of the app. Fresh is
// a start that keeps the history of an earlier one as it is.
type RecoverCommand struct {
	Fresh     bool
	Partition string
}

// RecoverResult has the result that still waits for delivery, if Outstanding.
type RecoverResult struct {
	ObservationUnknown bool
	Record             operation.Record
	Outstanding        bool
}

// Recover opens the shared journal for changes, once. It sends nothing: a
// preview is discarded and an intent without a result is retained as unknown. A
// fresh start delivers nothing and only discards a preview: over a record that is
// not settled it changes nothing and takes no change. A recovery that fails
// leaves the journal closed.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	result, err := s.openShared(ctx, cmd)
	if err != nil || !result.Outstanding || !result.Record.HasResult {
		return result, err
	}
	// Delivery remains available even when Setup could not be updated.
	if save := s.observe(ctx, result.Record); save != nil {
		result.ObservationUnknown = failure.Of(save) == failure.Unknown
	}
	// The owner could dismiss the task while Computer held its writer turn.
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	current, found, err := s.parts.Records.Load(ctx)
	if err != nil {
		s.shared.writable = false
		return nil, ErrUnconfirmed
	}
	if !found || durable(current) != durable(result.Record) {
		result.Outstanding = false
		result.Record = operation.Record{}
	}
	return result, nil
}

func (s *Service) openShared(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil || s.shared.ran {
		return nil, ErrUnavailable
	}
	s.shared.ran = true
	s.partition = cmd.Partition
	if cmd.Fresh {
		settled, err := s.reopened(ctx)
		if err != nil {
			return nil, err
		}
		s.shared.writable = settled
		return &RecoverResult{}, nil
	}
	record, outstanding, err := s.restarted(ctx)
	if err != nil {
		return nil, err
	}
	s.shared.writable = true
	result := &RecoverResult{Outstanding: outstanding}
	if outstanding {
		result.Record = record
	}
	return result, nil
}

// reopened makes of the shared journal what a start that keeps its history
// makes of it, and answers whether it takes changes. The gate is held.
func (s *Service) reopened(ctx context.Context) (settled bool, err error) {
	_, _, err = s.step(ctx, change{
		preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, free := operation.Reopen(held, found, at)
			settled = free
			return next, write, nil
		},
	})
	return settled, err
}

// restarted makes of the journal what a restart makes of it. The gate is held.
func (s *Service) restarted(ctx context.Context) (record operation.Record, outstanding bool, err error) {
	record, _, err = s.step(ctx, change{
		preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, waiting := operation.Recover(held, found, at)
			outstanding = waiting
			return next, write, nil
		},
	})
	return record, outstanding, err
}
