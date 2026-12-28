package check

import (
	"context"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var advancing = invocation.Call[wire.ComputerCheckAdvanceRequest, *computerv1.CheckAdvanceResponse]{
	Request: "ComputerCheckAdvanceRequest", Response: "ComputerCheckAdvanceResponse", Ended: ended[wire.ComputerCheckAdvanceRequest],
	Result: func(out *computerv1.CheckAdvanceResponse) (any, error) {
		return wire.ComputerCheckAdvanceResponse{OperationId: out.GetOperationId(), Phase: out.GetPhase(),
			SendAuthorized: out.GetSendAuthorized(), ReceiptDigest: out.ReceiptDigest}, nil
	},
}

// dispatch is the one stage that can authorize a Send.
const dispatch = "dispatch"

// stages are the owner steps by the stage that asks for them.
var stages = map[string]func(context.Context, Owner, string) (domain.Entry, error){
	dispatch: func(ctx context.Context, owner Owner, id string) (domain.Entry, error) { return owner.Arm(ctx, id) },
	"sent": func(ctx context.Context, owner Owner, id string) (domain.Entry, error) {
		return owner.RetainSend(ctx, id, true)
	},
	"unknown": func(ctx context.Context, owner Owner, id string) (domain.Entry, error) {
		return owner.RetainSend(ctx, id, false)
	},
	"confirm": func(ctx context.Context, owner Owner, id string) (domain.Entry, error) { return owner.Confirm(ctx, id) },
	"refuse": func(ctx context.Context, owner Owner, id string) (domain.Entry, error) {
		return owner.RefuseBeforeDispatch(ctx, id)
	},
}

// Advance records exactly one owner step of a prepared attempt. Only the
// dispatch stage authorizes a Send, and only when the owner armed it; this
// adapter never Sends. The body names the attempt, never this call's own
// identity.
func (s *Server) Advance(ctx context.Context, in *computerv1.CheckAdvanceRequest) (*computerv1.CheckAdvanceResponse, error) {
	step, known := stages[in.GetStage()]
	if !known || in.GetOperationId() == "" || in.GetOperationId() == invocation.Operation(ctx) {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	entry, err := step(ctx, s.owner, in.GetOperationId())
	if err != nil {
		return nil, err
	}
	out := &computerv1.CheckAdvanceResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase),
		SendAuthorized: in.GetStage() == dispatch}
	if entry.Receipt != nil {
		out.ReceiptDigest = &entry.Receipt.Digest
	}
	return out, nil
}
