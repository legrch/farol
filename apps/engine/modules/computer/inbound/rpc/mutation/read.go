package mutation

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ComputerConnectorMutationRead, *computerv1.ConnectorMutationResponse]{
	Request: "ComputerConnectorMutationRead", Response: "ComputerConnectorMutationResponse", Ended: ended[wire.ComputerConnectorMutationRead],
}

// Read reads what became of one effect.
func (s *Server) Read(ctx context.Context, in *computerv1.ConnectorMutationRead) (*computerv1.ConnectorMutationResponse, error) {
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := mutationct.ConnectorObserve(s.connector().Observe(ctx, service.ObserveQuery{Slot: s.slot, OperationID: in.GetOperationId(),
		Request: service.ConnectorObservation{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()}}))
	if err != nil {
		return nil, err
	}
	return MutationResult(s.slot, in.GetCallId(), in.GetOperationId(), in.GetWorkspaceId(), in.GetRelativePath(), nil, out)
}
