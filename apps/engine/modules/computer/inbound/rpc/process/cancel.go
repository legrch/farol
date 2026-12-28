package process

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.ComputerConnectorProcessCancel, *computerv1.ConnectorProcessCancelled]{
	Request: "ComputerConnectorProcessCancel", Response: "ComputerConnectorProcessCancelled", Ended: ended[wire.ComputerConnectorProcessCancel],
}

// Cancel asks one command to end. The cancel is an operation of its own, which
// cannot have the ID of the one it cancels.
func (s *Server) Cancel(ctx context.Context, in *computerv1.ConnectorProcessCancel) (*computerv1.ConnectorProcessCancelled, error) {
	operation := invocation.Operation(ctx)
	if operation == in.GetOperationId() {
		return nil, errRequest
	}
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := processct.ConnectorCancel(s.connector().Cancel(ctx, service.CancelCommand{Slot: s.slot, CancelOperationID: operation, OperationID: in.GetOperationId(), Handle: in.GetHandle()}))
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorProcessCancelled{Execution: executionMessage(s.slot.Execution()), CallId: in.GetCallId(), OperationId: in.GetOperationId(), Handle: in.GetHandle(),
		CancelOperationId: operation, Status: string(out.Status)}, nil
}
