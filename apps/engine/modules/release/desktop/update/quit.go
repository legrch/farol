package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

var eligibilities = map[string]rules.Eligibility{
	"eligible": rules.Eligible, "relaunch": rules.RequiresRelaunch, "unconfirmed": rules.Unconfirmed,
}

// quit is one normal Quit. Asking again joins the running attempt or answers
// the settled one, so a caller that got pending asks again for the receipt.
func (a *Adapter) quit() desktop.Method {
	return command(a, "ReleaseUpdateQuit", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateQuit) (*desktop.Outcome, error) {
		result, err := s.ApplyOnQuit(ctx, owner.ApplyOnQuitCommand{
			// A deadline no clock holds turns negative here or stays too large,
			// and the rules refuse both.
			Request:     rules.QuitRequest{Kind: body.Kind, DeadlineAt: int64(desktop.Uint(body.DeadlineAt))},
			Eligibility: eligibilities[body.Eligibility],
		})
		if err != nil {
			return failed(err)
		}
		return desktop.ShapedResult("ReleaseUpdateReceipt", receipt(result.Receipt), nil)
	})
}
