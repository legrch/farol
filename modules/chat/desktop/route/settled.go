package route

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/transport/desktop"
)

// The two ends the desktop reports: of a page run and of a response that could
// not be written.

var pages = map[string]turn.PageState{"completed": turn.PageCompleted, "not_submitted": turn.PageNotSubmitted, "unknown": turn.PageUnknown}

func (a adapter) settle(ctx context.Context, body wire.ChatRouteSettle) (*desktop.Outcome, error) {
	page := turn.Page{State: pages[body.State], Matches: body.Matches}
	if body.Code != nil {
		page.Code = turn.Code(*body.Code)
	}
	result, err := a.service.Settle(ctx, owner.SettleCommand{Turn: number[turn.ID](body.Turn), Page: page})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteSettled", wire.ChatRouteSettled{Host: host(result.Host), Code: present(result.Code), Acknowledge: result.Acknowledge})
}

func (a adapter) lost(ctx context.Context, body wire.ChatRouteRound) (*desktop.Outcome, error) {
	result, err := a.service.Lost(ctx, owner.LostCommand{Turn: number[turn.ID](body.Turn), Round: number[turn.RoundID](body.Round)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteLost", wire.ChatRouteLost{Ended: result.Ended, Code: present(result.Code), CallId: present(result.Call)})
}
