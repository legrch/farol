package check

import (
	"context"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var claiming = invocation.Call[wire.ComputerCheckClaimRequest, *computerv1.CheckClaimResponse]{
	Request: "ComputerCheckClaimRequest", Response: "ComputerCheckClaimResponse", Ended: ended[wire.ComputerCheckClaimRequest],
	Result: func(out *computerv1.CheckClaimResponse) (any, error) {
		return wire.ComputerCheckClaimResponse{OperationId: out.GetOperationId(), Phase: out.GetPhase(), First: out.GetFirst()}, nil
	},
}

// Claim captures the original attempt before any scope is resolved. Only the
// first claim of an operation is fresh; the body identity is the call's.
func (s *Server) Claim(ctx context.Context, in *computerv1.CheckClaimRequest) (*computerv1.CheckClaimResponse, error) {
	if in.GetOperationId() != invocation.Operation(ctx) {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	entry, first, err := s.owner.Claim(ctx, in.GetOperationId(), in.GetFingerprint())
	if err != nil {
		return nil, err
	}
	return &computerv1.CheckClaimResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase), First: first}, nil
}
