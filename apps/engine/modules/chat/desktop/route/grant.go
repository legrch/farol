package route

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// The permission of a Send and what came back of it.

var permits = map[turn.Permit]string{turn.Granted: "granted", turn.DeniedDrained: "drained", turn.DeniedEnded: "ended",
	turn.DeniedStale: "stale", turn.DeniedCancelled: "cancelled", turn.DeniedSpent: "spent"}

var activations = map[string]turn.Activation{"nothing": turn.SendNothing, "pressed": turn.SendPressed,
	"declined": turn.SendDeclined, "withheld": turn.SendWithheld, "lost": turn.SendLost, "unreadable": turn.SendUnreadable}

func (t *Turns) grant(ctx context.Context, body wire.ChatRouteGrant) (*desktop.Outcome, error) {
	result, err := t.service.Grant(ctx, owner.GrantCommand{Turn: number[turn.ID](body.Turn), Epoch: desktop.Uint(body.Epoch)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteGranted", wire.ChatRouteGranted{Permit: permits[result.Permit], Grant: decimal(result.Grant)})
}

func (t *Turns) report(ctx context.Context, body wire.ChatRouteReport) (*desktop.Outcome, error) {
	result, err := t.service.Report(ctx, owner.ReportCommand{Turn: number[turn.ID](body.Turn), Epoch: desktop.Uint(body.Epoch),
		Grant: number[turn.GrantID](body.Grant), Outcome: activations[body.Activation]})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteReported", wire.ChatRouteReported{Accepted: result.Accepted})
}
