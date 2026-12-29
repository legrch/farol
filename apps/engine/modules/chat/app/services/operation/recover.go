package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RecoverCommand reads the shared journal back at the start of the app. Fresh is
// a start that keeps the history of an earlier one as it is.
type RecoverCommand struct{ Fresh bool }

// RecoverResult has the result that still waits for delivery, if Outstanding.
type RecoverResult struct {
	Record      operation.Record
	Outstanding bool
}

// Recover opens the shared journal for changes, once. It sends nothing: a
// preview is discarded and an intent without a result is retained as unknown. A
// fresh start delivers nothing and only discards a preview: over a record that is
// not settled it changes nothing and takes no change. A recovery that fails
// leaves the journal closed.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if ctx.Err() != nil || s.shared.ran {
		return nil, ErrUnavailable
	}
	s.shared.ran = true
	if cmd.Fresh {
		settled, err := s.reopened(ctx)
		if err != nil {
			return nil, err
		}
		s.shared.writable = settled
		return &RecoverResult{}, nil
	}
	record, outstanding, _, err := s.restarted(ctx, operation.Journal{}, nil)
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
