package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

// busyCode is Computer's refusal of a promotion that Chat's own writer held off.
const busyCode = "CHAT_LIFECYCLE_BUSY"

func (p *Client) Promote(ctx context.Context, operation string, receipt peerport.ReadReceipt, capture selection.Capture, prompt string) (read.Turn, bool, error) {
	out, err := p.computer.Promote(ctx, intentpeer.PromoteRequest{
		OperationID: operation,
		Receipt:     intentpeer.Receipt(receipt),
		Capture:     given(capture),
		Prompt:      prompt,
	})
	if err != nil {
		var refused *failure.Error
		busy := errors.As(err, &refused) && refused.Kind() == failure.Refused && refused.Code() == busyCode
		return read.Turn{}, busy, err
	}
	return read.Turn{
		HandleID: out.HandleID,
		Binding:  turn.TurnBinding(out.Binding),
	}, false, nil
}
