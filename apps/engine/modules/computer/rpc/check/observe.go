package check

import (
	"context"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerCheckObserveRequest, *computerv1.CheckObserveResponse]{
	Request: "ComputerCheckObserveRequest", Response: "ComputerCheckObserveResponse", Ended: ended[wire.ComputerCheckObserveRequest],
	Result: func(out *computerv1.CheckObserveResponse) (any, error) {
		return wire.ComputerCheckObserveResponse{OperationId: out.GetOperationId(), Phase: out.GetPhase(), Mode: out.Mode,
			CheckId: out.CheckId, ReceiptDigest: out.ReceiptDigest, Delivery: out.GetDelivery(), ReceiptAvailable: out.GetReceiptAvailable()}, nil
	},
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
	entry, err := s.owner.Observe(ctx, in.GetOperationId())
	if err != nil {
		return nil, err
	}
	out := &computerv1.CheckObserveResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase),
		Delivery: "not_recorded", ReceiptAvailable: s.owner.ReceiptAvailable(ctx, in.GetOperationId())}
	if scope := entry.Scope; scope != nil {
		mode := string(scope.Mode)
		out.Mode, out.CheckId = &mode, optional(scope.CheckID)
	}
	if entry.Receipt != nil {
		out.ReceiptDigest = &entry.Receipt.Digest
	}
	return out, nil
}
