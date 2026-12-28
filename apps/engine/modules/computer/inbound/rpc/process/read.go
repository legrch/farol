package process

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ComputerConnectorProcessRead, *computerv1.ConnectorProcessResult]{
	Request: "ComputerConnectorProcessRead", Response: "ComputerConnectorProcessResult", Ended: ended[wire.ComputerConnectorProcessRead],
}

// Read reads one window of each output of a command.
func (s *Server) Read(ctx context.Context, in *computerv1.ConnectorProcessRead) (*computerv1.ConnectorProcessResult, error) {
	stdout, stdoutOK := offset(in.GetStdoutOffset())
	stderr, stderrOK := offset(in.GetStderrOffset())
	if !stdoutOK || !stderrOK {
		return nil, errRequest
	}
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := processct.ConnectorRead(s.connector().Read(ctx, service.ReadQuery{Slot: s.slot, OperationID: in.GetOperationId(),
		Request: service.OutputCommand{Handle: in.GetHandle(), StdoutOffset: stdout, StderrOffset: stderr}}))
	if err != nil {
		return nil, err
	}
	return ProcessResult(s.slot.Execution(), in, out)
}
