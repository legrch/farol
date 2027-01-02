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
	Response: "ComputerConnectorProcessResult",
	Ended:    ended[wire.ComputerConnectorProcessRead],
}

// Read reads one window of each output of a command.
func (s *Server) Read(ctx context.Context, in *computerv1.ConnectorProcessRead) (*computerv1.ConnectorProcessResult, error) {
	stdout, stdoutOK := offset(in.GetStdoutOffset())
	stderr, stderrOK := offset(in.GetStderrOffset())
	full := s.slot != nil && s.slot.Commands() == authority.FullCommands
	window := process.Window{
		Tail:         in.GetTail(),
		StdoutOffset: stdout,
		StderrOffset: stderr,
	}
	// Without full access a request may not so much as name a tail, even a false one.
	if !stdoutOK || !stderrOK || !full && in.Tail != nil || !window.Admits(full) {
		return nil, errRequest
	}
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := s.commands().ReadProcess(ctx, processsvc.ReadProcessQuery{
		OperationID: in.GetOperationId(),
		Handle:      in.GetHandle(),
		Window:      window,
	})
	if err != nil {
		return nil, err
	}
	return ProcessResult(s.slot.Execution(), in, out.Reading)
}
