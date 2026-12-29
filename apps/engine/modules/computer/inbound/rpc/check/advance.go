package check

import (
	"context"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	decision "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var advancing = invocation.Call[wire.ComputerCheckAdvanceRequest, *computerv1.CheckAdvanceResponse]{
	Request: "ComputerCheckAdvanceRequest", Response: "ComputerCheckAdvanceResponse", Ended: ended[wire.ComputerCheckAdvanceRequest],
}

// dispatch is the one stage that can authorize a Send.
const dispatch = "dispatch"

// stages are the owner steps by the stage that asks for them. The engine ends an
// armed check by itself, so no stage asks for that.
var stages = map[string]func(context.Context, Owner, string) (domain.Entry, error){
	dispatch: func(ctx context.Context, owner Owner, id string) (domain.Entry, error) {
		return owner.Arm(ctx, id)
	},
	"sent": func(ctx context.Context, owner Owner, id string) (domain.Entry, error) {
		return owner.RecordSend(ctx, id)
	},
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
	if (!known && in.GetStage() != "report") || (in.GetStage() == "report") != (in.GetPage() != nil) || in.GetOperationId() == "" || in.GetOperationId() == invocation.Operation(ctx) {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	if page := in.GetPage(); page != nil {
		result, err := checksvc.Report(ctx, s.owner, in.GetOperationId(), decision.Page{Dispatched: page.GetDispatched(), State: page.GetState(), Code: page.GetCode(), Acknowledged: page.GetAcknowledged()})
		if err != nil {
			return nil, err
		}
		return &computerv1.CheckAdvanceResponse{OperationId: in.GetOperationId(), Phase: string(result.Entry.Phase), Outcome: optional(result.Decision.Outcome), Code: optional(result.Decision.Code)}, nil
	}
	entry, err := step(ctx, s.owner, in.GetOperationId())
	if err != nil {
		return nil, err
	}
	return &computerv1.CheckAdvanceResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase),
		SendAuthorized: in.GetStage() == dispatch}, nil
}
