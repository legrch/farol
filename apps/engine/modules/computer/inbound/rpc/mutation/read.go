package mutation

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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
	out, err := s.writes().Observe(ctx, service.ObserveQuery{OperationID: in.GetOperationId(),
		Request: service.ConnectorObservation{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()}})
	var held *state.ConnectorOutcome
	if out != nil {
		held = out.Response
	}
	held, err = connectorAnswered(held, out != nil, err)
	if err != nil {
		return nil, err
	}
	return MutationResult(s.slot, in.GetCallId(), in.GetOperationId(), in.GetWorkspaceId(), in.GetRelativePath(), nil, held)
}
