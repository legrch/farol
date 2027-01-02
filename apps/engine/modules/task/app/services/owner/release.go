package owner

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ReleaseHandoffCommand is the exact selection returned by the owner's list.
type ReleaseHandoffCommand struct {
	Target task.Release
}

type ReleaseHandoffResult struct {
	ReleasedAt uint64
}

// ReleaseHandoff cannot race the original dispatch. It opens no provider route,
// changes no receipt and sends no stop.
func (s *Service) ReleaseHandoff(ctx context.Context, cmd ReleaseHandoffCommand) (*ReleaseHandoffResult, error) {
	parts, leave, err := s.entered(true)
	if err != nil {
		return nil, err
	}
	defer leave()
	target := cmd.Target
	if !task.ID(target.OperationID) || !task.ID(target.TaskID) || target.Revision == 0 || target.Binding == "" {
		return nil, domain.ErrInvalid
	}
	done, err := parts.Lifetime.Claim(capabilityport.ClaimParams{
		OperationID: target.OperationID,
		Caller:      owner,
	})
	if err != nil {
		return nil, err
	}
	defer done()
	at := s.d.Clock.Now().UnixMilli()
	if at <= 0 {
		return nil, domain.ErrUnavailable
	}
	recorded, err := parts.Journal.Release(ctx, repoport.ReleaseTaskParams{
		Owner:  parts.Origin.OwnerID,
		Target: target,
		At:     uint64(at),
	})
	if err != nil {
		return nil, err
	}
	return &ReleaseHandoffResult{ReleasedAt: recorded}, nil
}
