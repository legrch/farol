package intent

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/transport/desktop"
)

// Withdrawal has no known refusal of its own: every failure stays unknown.
// It is Concurrent for the reason given at admission.
func (a *Adapter) withdrawal() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatReadIntentWithdraw
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatReadIntentWithdraw", &in) != nil {
			return desktop.InvalidRequest()
		}
		v, err := a.Withdraw(ctx, r.OperationID, in)
		return desktop.ShapedResult("ChatReadIntentWithdrawn", v, err)
	}}
}

// Withdraw discards a preview that was never promoted.
func (a *Adapter) Withdraw(ctx context.Context, operation string, in wire.ChatReadIntentWithdraw) (*wire.ChatReadIntentWithdrawn, error) {
	if a.owner == nil {
		return nil, unavailable()
	}
	if _, err := a.owner.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: operation, Invalid: invalid(operation, "ChatReadIntentWithdraw", in), Receipt: receipt(in.Admission)}); err != nil {
		return nil, err
	}
	return &wire.ChatReadIntentWithdrawn{Admission: in.Admission}, nil
}
