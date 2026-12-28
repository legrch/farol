package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var ticking = completing[wire.ReleaseUpdateCommand]("ReleaseUpdateCommand")

// Scheduled is the tick of the desktop's timer.
func (s *Server) Scheduled(ctx context.Context, in *releasev1.UpdateCommand) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.ScheduledCheck(ctx, owner.ScheduledCheckCommand{})
		return err
	})
}
