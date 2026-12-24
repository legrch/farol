package relay

import (
	"context"

	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) returning() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatComputerReceipt
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatComputerReceipt", &in) != nil {
			return desktop.InvalidRequest()
		}
		e := a.Return(ctx, in)
		return desktop.ShapedResult("Empty", wire.Empty{}, e)
	}}
}

// Return acknowledges the receipt captured by the trusted relay client's actual
// parser; model arguments, socket writes and history are not receipt producers.
func (a *Adapter) Return(ctx context.Context, in wire.ChatComputerReceipt) error {
	if a == nil || a.owner == nil || ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ChatComputerReceipt", in) != nil {
		return workspacect.StoreUnavailable()
	}
	_, err := a.owner.Acknowledge(ctx, relaysvc.AcknowledgeCommand{Receipt: receipt(in)})
	return err
}
