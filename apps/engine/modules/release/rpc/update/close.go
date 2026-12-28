package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var closing = completing[wire.ReleaseUpdateCommand]("ReleaseUpdateCommand")

// Close is the desktop's Close: it stops new work and waits for what was issued,
// which the desktop still performs and answers. Every caller joins the one close.
func (s *Server) Close(ctx context.Context, in *releasev1.UpdateCommand) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Close(ctx, owner.CloseCommand{})
		return err
	})
}
