package route

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/transport/desktop"
)

func (a adapter) inspect(ctx context.Context, body wire.ChatRouteThread) (*desktop.Outcome, error) {
	result, err := a.service.Inspect(ctx, owner.InspectQuery{Thread: body.Thread})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteInspected", wire.ChatRouteInspected{Held: result.Held, Epoch: decimal(result.Epoch), Active: uint32(result.Active)})
}

func (a adapter) drain(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	_, err := a.service.Drain(ctx, owner.DrainCommand{})
	return done(err)
}
