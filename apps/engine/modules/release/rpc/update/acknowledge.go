package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var acknowledging = completing[wire.ReleaseUpdateAcknowledge]("ReleaseUpdateAcknowledge")

// Acknowledge records that the owner saw a notice.
func (s *Server) Acknowledge(ctx context.Context, in *releasev1.UpdateAcknowledge) (*releasev1.UpdateCompleted, error) {
	return s.complete(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		_, err := updater.Acknowledge(ctx, owner.AcknowledgeCommand{Key: in.GetKey()})
		return err
	})
}
