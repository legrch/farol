package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var eligibilities = map[string]rules.Eligibility{
	"eligible": rules.Eligible, "relaunch": rules.RequiresRelaunch, "unconfirmed": rules.Unconfirmed,
}

var quitting = shaped[wire.ReleaseUpdateQuit, *releasev1.UpdateReceipt]("ReleaseUpdateQuit", "ReleaseUpdateReceipt")

// Quit is one normal Quit. Asking again joins the running attempt or answers the
// settled one, so a caller that got pending asks again for the receipt.
func (s *Server) Quit(ctx context.Context, in *releasev1.UpdateQuit) (answer *releasev1.UpdateReceipt, err error) {
	err = s.command(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		result, err := updater.ApplyOnQuit(ctx, owner.ApplyOnQuitCommand{
			// A deadline no clock holds turns negative here or stays too large,
			// and the rules refuse both.
			Request:     rules.QuitRequest{Kind: in.GetKind(), DeadlineAt: int64(in.GetDeadlineAt())},
			Eligibility: eligibilities[in.GetEligibility()],
		})
		if err != nil {
			return err
		}
		answer = receipt(result.Receipt)
		return nil
	})
	return answer, err
}
