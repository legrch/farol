package check

import (
	"context"
	decision "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerCheckObserveRequest, *computerv1.CheckObserveResponse]{
	Request: "ComputerCheckObserveRequest", Response: "ComputerCheckObserveResponse", Ended: ended[wire.ComputerCheckObserveRequest],
}

// Observe is the read-only view of one original attempt. Polling it never
// publishes a phase, arms an expectation or obtains another dispatch right.
func (s *Server) Observe(ctx context.Context, in *computerv1.CheckObserveRequest) (*computerv1.CheckObserveResponse, error) {
	if in.GetOperationId() == "" {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	observed, err := s.owner.Observe(ctx, in.GetOperationId())
	if err != nil {
		return nil, err
	}
	entry := observed.Entry
	out := &computerv1.CheckObserveResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase),
		Delivery: "not_recorded", Settling: observed.Settling, Attachment: optional(string(observed.Attachment))}
	if scope := entry.Scope; scope != nil {
		mode := string(scope.Mode)
		out.Mode, out.CheckId = &mode, optional(scope.CheckID)
	}
	if entry.Receipt != nil {
		out.ReceiptDigest = &entry.Receipt.Digest
	}
	verdict := decision.DecideJournal(decision.Journal{
		Phase: out.Phase, Settling: observed.Settling, Replay: in.GetReplay(),
		Receipt: out.GetReceiptDigest() != "", Attachment: string(observed.Attachment),
	})
	out.Outcome, out.Code = verdict.Outcome, optional(verdict.Code)
	return out, nil
}
