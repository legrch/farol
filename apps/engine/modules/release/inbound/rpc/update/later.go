package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var deferring = completing[wire.ReleaseUpdateChoice]("ReleaseUpdateChoice")

// Later puts off the build of the offer that was shown.
func (s *Server) Later(ctx context.Context, in *releasev1.UpdateChoice) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Later(ctx, owner.LaterCommand{Offer: in.GetOffer()})
		return err
	})
}
