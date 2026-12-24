package route

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The admission of a turn, in the order Receive, Admit, Begin, Start.

func (t *Turns) receive(ctx context.Context, body wire.ChatRouteReceive) (*envelope.Outcome, error) {
	mentions := make([]turn.Mention, len(body.Mentions))
	for i, mention := range body.Mentions {
		mentions[i] = turn.Mention{ID: mention.Id, Call: mention.Call}
	}
	result, err := t.service.Receive(ctx, owner.ReceiveCommand{Request: turn.Request{
		Thread: body.Thread, Key: body.Key, Binding: body.Binding, Mentions: mentions}})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteReceived", wire.ChatRouteReceived{Turn: decimal(result.Turn), Round: decimal(result.Round), Continuation: result.Continuation})
}

func (t *Turns) admit(ctx context.Context, body wire.ChatRouteAdmit) (*envelope.Outcome, error) {
	_, err := t.service.Admit(ctx, owner.AdmitCommand{Turn: number[turn.ID](body.Turn), Intent: body.Intent})
	return done(err)
}

func (t *Turns) abandon(ctx context.Context, body wire.ChatRouteTurn) (*envelope.Outcome, error) {
	_, err := t.service.Abandon(ctx, owner.AbandonCommand{Turn: number[turn.ID](body.Turn)})
	return done(err)
}

func (t *Turns) begin(ctx context.Context, body wire.ChatRouteTurn) (*envelope.Outcome, error) {
	result, err := t.service.Begin(ctx, owner.BeginCommand{Turn: number[turn.ID](body.Turn)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteBegun", wire.ChatRouteBegun{Epoch: decimal(result.Epoch), Admission: result.Admission})
}

func (t *Turns) start(ctx context.Context, body wire.ChatRouteTurn) (*envelope.Outcome, error) {
	result, err := t.service.Start(ctx, owner.StartCommand{Turn: number[turn.ID](body.Turn)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteStarted", wire.ChatRouteStarted{Epoch: decimal(result.Epoch)})
}

func (t *Turns) refuse(ctx context.Context, body wire.ChatRouteRefuse) (*envelope.Outcome, error) {
	result, err := t.service.Refuse(ctx, owner.RefuseCommand{Turn: number[turn.ID](body.Turn), Code: turn.Code(body.Code)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteHost", wire.ChatRouteHost{Host: host(result.Host), Code: present(result.Code)})
}
