package process

import (
	"context"
	"strings"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ComputerConnectorProcessStart, *computerv1.ConnectorProcessStarted]{
	Request: "ComputerConnectorProcessStart", Response: "ComputerConnectorProcessStarted", Ended: ended[wire.ComputerConnectorProcessStart],
}

// Start starts one command. The owner asks the check of the slot itself, before
// the dispatch.
func (s *Server) Start(ctx context.Context, in *computerv1.ConnectorProcessStart) (*computerv1.ConnectorProcessStarted, error) {
	full := s.slot != nil && s.slot.Commands() == authority.FullCommands
	if full && (in.GetAccess() != "full" || in.Write != nil) || !full && (in.Access != nil || in.Write == nil) {
		return nil, authority.Fail("PROCESS_ACCESS_MISMATCH", "computer-policy")
	}
	if in.KeepStdinOpen != nil && !full || in.GetKeepStdinOpen() && in.Stdin != nil {
		return nil, errRequest
	}
	if !authority.CommandCwd(in.GetRelativeCwd(), full) || !full && in.GetWorkspaceId() == "" || strings.ContainsRune(in.GetCommand(), 0) {
		return nil, errRequest
	}
	request := process.ShellInput{KeepStdinOpen: in.GetKeepStdinOpen(), WorkspaceID: in.GetWorkspaceId(), RelativeCwd: in.GetRelativeCwd(), Command: in.GetCommand(), Stdin: in.GetStdin(), Write: in.GetWrite()}
	current := execution(in.GetExecution())
	operation := invocation.Operation(ctx)
	shell := s.commands().ForShell(func(ctx context.Context) error { return s.check(ctx, current) }, nil)
	out, err := processct.ConnectorShell(shell.Shell(ctx, service.ShellCommand{
		OperationID: operation, CallID: in.GetCallId(), Input: request, Full: in.GetAccess() == "full",
	}))
	if err != nil {
		return nil, err
	}
	if out == nil || out.OperationID != operation || !envelope.ValidID(out.Handle) {
		return nil, unknown()
	}
	return &computerv1.ConnectorProcessStarted{Execution: executionMessage(s.slot.Execution()), CallId: in.GetCallId(), OperationId: operation, Handle: out.Handle}, nil
}
