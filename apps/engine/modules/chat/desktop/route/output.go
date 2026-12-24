package route

import (
	"context"
	"encoding/json"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The tool calls of a turn and the responses that carry it to the host.

func (t *Turns) call(ctx context.Context, body wire.ChatRouteCall) (*envelope.Outcome, error) {
	result, err := t.service.Call(ctx, owner.CallCommand{Turn: number[turn.ID](body.Turn), Request: body.Request, Digest: body.Digest})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteCalled", wire.ChatRouteCalled{CallId: result.CallID})
}

func echoes(items []wire.ChatRouteEcho) []turn.Echo {
	replayed := make([]turn.Echo, len(items))
	for i, item := range items {
		replayed[i] = turn.Echo{ID: item.Id, Unreadable: item.Digest == nil}
		if item.Digest != nil {
			replayed[i].Digest = *item.Digest
		}
	}
	return replayed
}

// output answers a refused continuation with its code and, as data, why.
func (t *Turns) output(ctx context.Context, body wire.ChatRouteReplay) (*envelope.Outcome, error) {
	result, err := t.service.Output(ctx, owner.OutputCommand{Turn: number[turn.ID](body.Turn), Replay: turn.Replay{
		Key: body.Key, Binding: body.Binding, Unreadable: body.Unreadable,
		Calls: echoes(body.Calls), Outputs: echoes(body.Outputs)}})
	if err != nil {
		refused, failed := refusal(err)
		if refused != nil && result != nil && result.Reason != "" {
			refused.Data, failed = json.Marshal(wire.ChatRouteOutputRefusal{Reason: string(result.Reason)})
		}
		return refused, failed
	}
	value := wire.ChatRouteOutput{CallId: result.CallID, Round: decimal(result.Round), Code: present(result.Code)}
	if result.Host != turn.HostNothing {
		word := host(result.Host)
		value.Host = &word
	}
	return answer("ChatRouteOutput", value)
}

func (t *Turns) finish(ctx context.Context, body wire.ChatRouteRound) (*envelope.Outcome, error) {
	_, err := t.service.Finish(ctx, owner.FinishCommand{Turn: number[turn.ID](body.Turn), Round: number[turn.RoundID](body.Round)})
	return done(err)
}

func (t *Turns) deliver(ctx context.Context, body wire.ChatRouteDeliver) (*envelope.Outcome, error) {
	_, err := t.service.Deliver(ctx, owner.DeliverCommand{Turn: number[turn.ID](body.Turn), Answer: body.Answer})
	return done(err)
}

func (t *Turns) breakStream(ctx context.Context, body wire.ChatRouteTurn) (*envelope.Outcome, error) {
	_, err := t.service.Break(ctx, owner.BreakCommand{Turn: number[turn.ID](body.Turn)})
	return done(err)
}
