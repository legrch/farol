package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var skipping = completing[wire.ReleaseUpdateChoice]("ReleaseUpdateChoice")

// Skip declines the build of the offer that was shown.
func (s *Server) Skip(ctx context.Context, in *releasev1.UpdateChoice) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Skip(ctx, owner.SkipCommand{Offer: in.GetOffer()})
		return err
	})
}
