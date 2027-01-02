package mutation

import (
	"context"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ComputerConnectorMutationRead, *computerv1.ConnectorMutationResponse]{
	Response: "ComputerConnectorMutationResponse",
}

// Read reads what became of one effect.
func (s *Server) Read(ctx context.Context, in *computerv1.ConnectorMutationRead) (*computerv1.ConnectorMutationResponse, error) {
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := s.writes().ObserveMutation(ctx, mutationsvc.ObserveMutationQuery{OperationID: in.GetOperationId(),
		Request: mutationsvc.ConnectorObservation{
			WorkspaceID:  in.GetWorkspaceId(),
			RelativePath: in.GetRelativePath(),
		}})
	var held *mutation.ConnectorOutcome
	if out != nil {
		held = out.Response
	}
	held, err = connectorAnswered(held, out != nil, err)
	if err != nil {
		return nil, err
	}
	return MutationResult(s.slot, in.GetCallId(), in.GetOperationId(), in.GetWorkspaceId(), in.GetRelativePath(), nil, held)
}
