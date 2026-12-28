package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var checking = completing[wire.ReleaseUpdateCheck]("ReleaseUpdateCheck")

// Check looks for a newer build.
func (s *Server) Check(ctx context.Context, in *releasev1.UpdateCheck) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Check(ctx, owner.CheckCommand{Manual: in.GetManual()})
		return err
	})
}
