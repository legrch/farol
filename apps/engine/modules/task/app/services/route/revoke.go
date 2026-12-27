package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// RevokeCommand forgets the approved route.
type RevokeCommand struct{}

// RevokeResult is its answer.
type RevokeResult struct{ Outcome }

// Revoke forgets the route; where there is none it is done. It does not wait for
// an approval that is being made: that one saves nothing after this, because the
// settings are no longer those it was made over.
func (s *Service) Revoke(ctx context.Context, _ RevokeCommand) (*RevokeResult, error) {
	if ctx.Err() != nil {
		return &RevokeResult{refused(codex.RouteUnavailable)}, nil
	}
	return &RevokeResult{answered(s.d.Settings.Clear(ctx))}, nil
}
