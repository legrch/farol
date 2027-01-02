package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

// busyCode is Computer's refusal of a promotion that Chat's own writer held off.
const busyCode = "CHAT_LIFECYCLE_BUSY"

// Promote returns Busy with the error when the writer refuses the promotion.
func (p *Client) Promote(ctx context.Context, params peerport.PromoteParams) (*peerport.PromoteResult, error) {
	out, err := p.computer.Promote(ctx, intentpeer.PromoteRequest{
		OperationID: params.Operation,
		Receipt:     intentpeer.Receipt(params.Receipt),
		Capture:     given(params.Capture),
		Prompt:      params.Prompt,
	})
	if err != nil {
		var refused *failure.Error
		busy := errors.As(err, &refused) && refused.Kind() == failure.Refused && refused.Code() == busyCode
		if !busy {
			return nil, err
		}
		return &peerport.PromoteResult{Busy: busy}, err
	}
	return &peerport.PromoteResult{
		Turn: read.Turn{
			HandleID: out.HandleID,
			Binding:  turn.TurnBinding(out.Binding),
		},
		Busy: false,
	}, nil
}
