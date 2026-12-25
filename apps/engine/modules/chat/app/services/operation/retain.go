package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RetainCommand hands over how an operation ended. BeforeDispatch says that it
// stopped before its intent, so nothing was sent.
type RetainCommand struct {
	Journal        operation.Journal
	ID             string
	Result         operation.Result
	BeforeDispatch bool
}

type RetainResult struct{ Record operation.Record }

// Retain keeps a result until its delivery is acknowledged. It takes no lease: an
// update waits for the operation before this step and after it.
func (s *Service) Retain(ctx context.Context, cmd RetainCommand) (*RetainResult, error) {
	record, _, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			if cmd.BeforeDispatch {
				return operation.Refuse(held, found, cmd.ID, cmd.Result, at)
			}
			return operation.Retain(cmd.Journal, held, found, cmd.ID, cmd.Result, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &RetainResult{record}, nil
}
