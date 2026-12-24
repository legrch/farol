package route

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (t *Turns) inspect(ctx context.Context, body wire.ChatRouteThread) (*desktop.Outcome, error) {
	result, err := t.service.Inspect(ctx, owner.InspectQuery{Thread: body.Thread})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteInspected", wire.ChatRouteInspected{Held: result.Held, Epoch: decimal(result.Epoch), Active: uint32(result.Active)})
}

func (t *Turns) drain(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	result, err := t.service.Drain(ctx, owner.DrainCommand{})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteDrained", wire.ChatRouteDrained{Owing: result.Owing})
}
