package process

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var writing = invocation.Call[wire.ComputerConnectorProcessInput, *computerv1.ConnectorProcessWritten]{
	Response: "ComputerConnectorProcessWritten",
	Ended:    ended[wire.ComputerConnectorProcessInput],
}

func (s *Server) Input(ctx context.Context, in *computerv1.ConnectorProcessInput) (*computerv1.ConnectorProcessWritten, error) {
	id := invocation.Operation(ctx)
	if id == in.GetOperationId() || in.GetText() == "" && !in.GetClose() {
		return nil, errRequest
	}
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := s.commands().SendInput(ctx, processsvc.SendInputCommand{
		OperationID:      in.GetOperationId(),
		Handle:           in.GetHandle(),
		InputOperationID: id,
		Sequence:         in.GetSequence(),
		Text:             in.GetText(),
		Close:            in.GetClose(),
	})
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorProcessWritten{
		Execution:        executionMessage(s.slot.Execution()),
		CallId:           in.GetCallId(),
		OperationId:      in.GetOperationId(),
		Handle:           in.GetHandle(),
		InputOperationId: id,
		NextSequence:     out.NextSequence,
		Closed:           in.GetClose(),
	}, nil
}
