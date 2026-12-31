package process

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ComputerConnectorProcessRead, *computerv1.ConnectorProcessResult]{
	Response: "ComputerConnectorProcessResult", Ended: ended[wire.ComputerConnectorProcessRead],
}

// Read reads one window of each output of a command.
func (s *Server) Read(ctx context.Context, in *computerv1.ConnectorProcessRead) (*computerv1.ConnectorProcessResult, error) {
	stdout, stdoutOK := offset(in.GetStdoutOffset())
	stderr, stderrOK := offset(in.GetStderrOffset())
	full := s.slot != nil && s.slot.Commands() == authority.FullCommands
	if !stdoutOK || !stderrOK || !full && (max(stdout, stderr) > process.MaximumOutput || in.Tail != nil) || in.GetTail() && (stdout != 0 || stderr != 0) {
		return nil, errRequest
	}
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := s.commands().Read(ctx, processsvc.ReadQuery{OperationID: in.GetOperationId(),
		Handle: in.GetHandle(), Window: process.Window{Tail: in.GetTail(), StdoutOffset: stdout, StderrOffset: stderr}})
	if err != nil {
		return nil, err
	}
	return ProcessResult(s.slot.Execution(), in, out.Reading)
}
