package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// RevokeCommand forgets the approved route.
type RevokeCommand struct{}

// RevokeResult is its answer.
type RevokeResult struct{ Outcome }

// Revoke forgets the route; where there is none it is done. An approval that is
// being made holds it off, or it would be saved after this.
func (s *Service) Revoke(ctx context.Context, _ RevokeCommand) (*RevokeResult, error) {
	leave := s.enter()
	if leave == nil {
		return &RevokeResult{refused(codex.ChangeInProgress)}, nil
	}
	defer leave()
	if ctx.Err() != nil {
		return &RevokeResult{refused(codex.RouteUnavailable)}, nil
	}
	return &RevokeResult{answered(s.d.Settings.Clear(ctx))}, nil
}
