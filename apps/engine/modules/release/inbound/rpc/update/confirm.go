package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var confirming = completing[wire.ReleaseUpdateConfirm]("ReleaseUpdateConfirm")

// Confirm installs what is ready though that interrupts the browser.
func (s *Server) Confirm(ctx context.Context, in *releasev1.UpdateConfirm) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.ConfirmRestart(ctx, owner.ConfirmRestartCommand{Version: in.GetVersion()})
		return err
	})
}
