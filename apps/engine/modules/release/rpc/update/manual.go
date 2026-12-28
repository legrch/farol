package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var searching = completing[wire.ReleaseUpdateCommand]("ReleaseUpdateCommand")

// Manual looks for a newer build as the owner asked, and prepares it for one who
// opted in.
func (s *Server) Manual(ctx context.Context, in *releasev1.UpdateCommand) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.ManualCheck(ctx, owner.ManualCheckCommand{})
		return err
	})
}
