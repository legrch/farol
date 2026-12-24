package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var eligibilities = map[string]rules.Eligibility{
	"eligible": rules.Eligible, "relaunch": rules.RequiresRelaunch, "unconfirmed": rules.Unconfirmed,
}

// quit is one normal Quit. Asking again joins the running attempt or answers
// the settled one, so a caller that got pending asks again for the receipt.
func (a *Adapter) quit() envelope.Method {
	return command(a, "ReleaseUpdateQuit", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateQuit) (*envelope.Outcome, error) {
		result, err := s.ApplyOnQuit(ctx, owner.ApplyOnQuitCommand{
			// A deadline no clock holds turns negative here or stays too large,
			// and the rules refuse both.
			Request:     rules.QuitRequest{Kind: body.Kind, DeadlineAt: int64(envelope.Uint(body.DeadlineAt))},
			Eligibility: eligibilities[body.Eligibility],
		})
		if err != nil {
			return failed(err)
		}
		return envelope.ShapedResult("ReleaseUpdateReceipt", receipt(result.Receipt), nil)
	})
}
