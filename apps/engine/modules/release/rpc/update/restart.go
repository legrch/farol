package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var restarting = completing[wire.ReleaseUpdateCommand]("ReleaseUpdateCommand")

// Restart installs what is ready.
func (s *Server) Restart(ctx context.Context, in *releasev1.UpdateCommand) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Restart(ctx, owner.RestartCommand{})
		return err
	})
}
