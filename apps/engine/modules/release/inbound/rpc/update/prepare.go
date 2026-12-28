package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var preparing = completing[wire.ReleaseUpdatePrepare]("ReleaseUpdatePrepare")

// Prepare replaces the admitted package only when the request names its build.
func (s *Server) Prepare(ctx context.Context, in *releasev1.UpdatePrepare) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.PrepareLocal(ctx, owner.PrepareLocalCommand{Replacing: in.ExpectedBuildId != nil, BuildID: in.GetExpectedBuildId()})
		return err
	})
}
