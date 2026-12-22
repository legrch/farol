package route

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/transport/desktop"
)

// The admission of a turn, in the order Receive, Admit, Begin, Start.

func (a adapter) receive(ctx context.Context, body wire.ChatRouteReceive) (*desktop.Outcome, error) {
	mentions := make([]turn.Mention, len(body.Mentions))
	for i, mention := range body.Mentions {
		mentions[i] = turn.Mention{ID: mention.Id, Call: mention.Call}
	}
	result, err := a.service.Receive(ctx, owner.ReceiveCommand{Request: turn.Request{
		Thread: body.Thread, Key: body.Key, Binding: body.Binding, Mentions: mentions}})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteReceived", wire.ChatRouteReceived{Turn: decimal(result.Turn), Round: decimal(result.Round), Continuation: result.Continuation})
}

func (a adapter) admit(ctx context.Context, body wire.ChatRouteAdmit) (*desktop.Outcome, error) {
	_, err := a.service.Admit(ctx, owner.AdmitCommand{Turn: number[turn.ID](body.Turn), Intent: body.Intent})
	return done(err)
}

func (a adapter) abandon(ctx context.Context, body wire.ChatRouteTurn) (*desktop.Outcome, error) {
	_, err := a.service.Abandon(ctx, owner.AbandonCommand{Turn: number[turn.ID](body.Turn)})
	return done(err)
}

func (a adapter) begin(ctx context.Context, body wire.ChatRouteTurn) (*desktop.Outcome, error) {
	result, err := a.service.Begin(ctx, owner.BeginCommand{Turn: number[turn.ID](body.Turn)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteBegun", wire.ChatRouteBegun{Epoch: decimal(result.Epoch), Admission: result.Admission})
}

func (a adapter) start(ctx context.Context, body wire.ChatRouteTurn) (*desktop.Outcome, error) {
	result, err := a.service.Start(ctx, owner.StartCommand{Turn: number[turn.ID](body.Turn)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteStarted", wire.ChatRouteStarted{Epoch: decimal(result.Epoch)})
}

func (a adapter) refuse(ctx context.Context, body wire.ChatRouteRefuse) (*desktop.Outcome, error) {
	result, err := a.service.Refuse(ctx, owner.RefuseCommand{Turn: number[turn.ID](body.Turn), Code: turn.Code(body.Code)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteHost", wire.ChatRouteHost{Host: host(result.Host), Code: present(result.Code)})
}
