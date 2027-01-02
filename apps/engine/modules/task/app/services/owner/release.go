package owner

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ReleaseCommand is the exact selection returned by the owner's list.
type ReleaseCommand struct {
	Target task.Release
}

type ReleaseResult struct {
	ReleasedAt uint64
}

// Release cannot race the original dispatch. It opens no provider route,
// changes no receipt and sends no stop.
func (s *Service) Release(ctx context.Context, cmd ReleaseCommand) (*ReleaseResult, error) {
	parts, leave, err := s.entered(true)
	if err != nil {
		return nil, err
	}
	defer leave()
	target := cmd.Target
	if !task.ID(target.OperationID) || !task.ID(target.TaskID) || target.Revision == 0 || target.Binding == "" {
		return nil, domain.ErrInvalid
	}
	done, err := parts.Lifetime.Claim(target.OperationID, owner)
	if err != nil {
		return nil, err
	}
	defer done()
	at := s.d.Clock.Now().UnixMilli()
	if at <= 0 {
		return nil, domain.ErrUnavailable
	}
	recorded, err := parts.Journal.Release(ctx, parts.Origin.OwnerID, target, uint64(at))
	if err != nil {
		return nil, err
	}
	return &ReleaseResult{ReleasedAt: recorded}, nil
}
