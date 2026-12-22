package relay

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) observation() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var input wire.ChatComputerMutationRead
		if r.OperationID != "" || desktop.DecodeBody(r, "ChatComputerMutationRead", &input) != nil {
			return desktop.InvalidRequest()
		}
		output, err := a.Observe(ctx, input)
		if err != nil {
			return nil, err
		}
		return desktop.ShapedResult("ChatComputerMutationObservation", output, nil)
	}}
}

// Observe reads the retained attempt of one mutation call.
func (a *Adapter) Observe(ctx context.Context, input wire.ChatComputerMutationRead) (*wire.ChatComputerMutationObservation, error) {
	if a == nil || a.owner == nil || ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ChatComputerMutationRead", input) != nil {
		return nil, invalid()
	}
	out, err := a.owner.Observe(ctx, relaysvc.ObserveQuery{Handle: input.HandleId, CallID: input.CallId})
	if err != nil {
		return nil, err
	}
	result, err := mutationResult(out.Operation, out.Outcome)
	if err != nil {
		return nil, err
	}
	return &wire.ChatComputerMutationObservation{HandleId: input.HandleId, CallId: input.CallId, Result: *result}, nil
}
